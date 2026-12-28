// Command tf2mcp serves allowlisted go-task tasks as MCP tools.
//
//	tf2mcp serve   [--config tf2mcp.toml] [--stdio | --http ADDR] [--read-only]
//	tf2mcp catalog [--config tf2mcp.toml] [--dir D] [--out TOOLS.md] [--check]
//	tf2mcp check   [--config tf2mcp.toml] [--dir D]
//	tf2mcp --version
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/shaoyanji/tf2mcp"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "0.1.0"

const usage = `usage:
  tf2mcp serve   [--config tf2mcp.toml] [--dir D] [--stdio | --http ADDR] [--read-only]
  tf2mcp catalog [--config tf2mcp.toml] [--dir D] [--out TOOLS.md] [--check]
  tf2mcp check   [--config tf2mcp.toml] [--dir D]
  tf2mcp --version
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is main without the process globals, so tests can drive it.
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "--version", "-version", "version":
		fmt.Fprintln(stdout, "tf2mcp "+version)
		return 0
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	case "serve":
		return cmdServe(ctx, args[1:], stdin, stdout, stderr)
	case "catalog":
		return cmdCatalog(ctx, args[1:], stdout, stderr)
	case "check":
		return cmdCheck(ctx, args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "tf2mcp: unknown command %q\n%s", args[0], usage)
	return 2
}

func newFlags(name string, stderr io.Writer) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("tf2mcp "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs, fs.String("config", "tf2mcp.toml", "path to the allowlist")
}

// dirFlag adds --dir, which overrides server.dir (for example to point one
// allowlist at several checkouts).
func dirFlag(fs *flag.FlagSet) *string {
	return fs.String("dir", "", "override server.dir (the directory the Taskfile lives in)")
}

// load reads the allowlist, resolves its paths against the config's directory,
// discovers tasks with the real `task` and builds the tools.
func load(ctx context.Context, config, dir string, readOnly bool) (*tf2mcp.Allowlist, *tf2mcp.Built, error) {
	al, err := tf2mcp.LoadAllowlist(config)
	if err != nil {
		return nil, nil, err
	}
	abs, err := filepath.Abs(config)
	if err != nil {
		return nil, nil, err
	}
	al.ResolvePaths(filepath.Dir(abs))
	if dir != "" {
		// An explicit --dir wins over the allowlist's dir.
		if al.Server.Dir, err = filepath.Abs(dir); err != nil {
			return nil, nil, err
		}
	}
	opts := tf2mcp.Options{ReadOnly: readOnly}
	d, err := tf2mcp.Discover(ctx, al.Server, opts)
	if err != nil {
		return nil, nil, err
	}
	b, err := tf2mcp.Build(al, d, opts)
	if err != nil {
		return nil, nil, err
	}
	return al, b, nil
}

func envTrue(names ...string) bool {
	for _, n := range names {
		if strings.EqualFold(os.Getenv(n), "true") {
			return true
		}
	}
	return false
}

func cmdServe(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs, config := newFlags("serve", stderr)
	dir := dirFlag(fs)
	stdio := fs.Bool("stdio", false, "serve JSON-RPC over stdin/stdout (default when --http is not given)")
	httpAddr := fs.String("http", "", "serve Streamable HTTP (JSON mode) on ADDR, e.g. 127.0.0.1:8787 (a bare port binds 127.0.0.1)")
	ro := fs.Bool("read-only", false, "hide mutate tools (also FLEET_READONLY=true or TF2MCP_READONLY=true)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "tf2mcp serve: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *stdio && *httpAddr != "" {
		fmt.Fprintln(stderr, "tf2mcp serve: choose --stdio or --http, not both")
		return 2
	}
	addr := *httpAddr
	if addr != "" && !strings.Contains(addr, ":") {
		addr = "127.0.0.1:" + addr
	}
	token := os.Getenv("TF2MCP_TOKEN")
	if addr != "" {
		if err := tf2mcp.CheckListenAddr(addr, token); err != nil {
			fmt.Fprintln(stderr, "tf2mcp serve:", err)
			return 2
		}
	}
	readOnly := *ro || envTrue("FLEET_READONLY", "TF2MCP_READONLY")
	al, built, err := load(ctx, *config, *dir, readOnly)
	if err != nil {
		fmt.Fprintln(stderr, "tf2mcp serve:", err)
		return 1
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	for _, r := range built.Refused {
		log.Warn("task not exposed", "task", r.Task, "reason", r.Reason)
	}
	for _, w := range built.Warnings {
		log.Warn("scanner", "warning", w)
	}
	m := &tf2mcp.MCP{Name: "tf2mcp", Version: version, Tools: built.Tools, Logger: log,
		WriteTimeout: al.Server.Timeout + 30*time.Second}
	log.Info("starting", "version", version, "tools", len(built.Tools), "read_only", readOnly)
	if addr == "" {
		if err := m.ServeStdio(ctx, stdin, stdout); err != nil {
			log.Error("stdio stopped", "err", err)
			return 1
		}
		return 0
	}
	if token == "" {
		log.Warn("TF2MCP_TOKEN is unset: no authentication (loopback only)")
	}
	log.Info("listening", "addr", addr)
	if err := m.ListenAndServe(ctx, addr, token); err != nil {
		log.Error("server stopped", "err", err)
		return 1
	}
	return 0
}

func cmdCatalog(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs, config := newFlags("catalog", stderr)
	dir := dirFlag(fs)
	out := fs.String("out", "", "write the catalog to this file (default: stdout; with --check: TOOLS.md)")
	check := fs.Bool("check", false, "exit 1 if --out differs from the generated catalog")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_, built, err := load(ctx, *config, *dir, false)
	if err != nil {
		fmt.Fprintln(stderr, "tf2mcp catalog:", err)
		return 1
	}
	for _, r := range built.Refused {
		fmt.Fprintf(stderr, "tf2mcp catalog: %s is not exposed: %s\n", r.Task, r.Reason)
	}
	text := tf2mcp.Catalog(built.Tools)
	switch {
	case *check:
		path := *out
		if path == "" {
			path = "TOOLS.md"
		}
		have, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(stderr, "tf2mcp catalog:", err)
			return 1
		}
		if string(have) != text {
			fmt.Fprintf(stderr, "tf2mcp catalog: %s is stale (first difference at line %d); regenerate with: tf2mcp catalog --config %s --out %s\n",
				path, firstDiffLine(string(have), text), *config, path)
			return 1
		}
		fmt.Fprintf(stdout, "%s is up to date (%d tools)\n", path, len(built.Tools))
	case *out != "":
		if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
			fmt.Fprintln(stderr, "tf2mcp catalog:", err)
			return 1
		}
		fmt.Fprintf(stdout, "wrote %s (%d tools)\n", *out, len(built.Tools))
	default:
		fmt.Fprint(stdout, text)
	}
	return 0
}

func firstDiffLine(a, b string) int {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) && i < len(bl); i++ {
		if al[i] != bl[i] {
			return i + 1
		}
	}
	return min(len(al), len(bl)) + 1
}

// cmdCheck reports every problem with the allowlist against the real Taskfile.
// A task that would not become a tool (unknown, gated, bad variables, bad
// patterns) is an error; scanner warnings are not.
func cmdCheck(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs, config := newFlags("check", stderr)
	dir := dirFlag(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_, built, err := load(ctx, *config, *dir, false)
	if err != nil {
		fmt.Fprintln(stderr, "tf2mcp check:", err)
		return 1
	}
	for _, t := range built.Tools {
		fmt.Fprintf(stdout, "ok       %s -> %s (%s)\n", t.Task, t.Name, t.Mode)
	}
	for _, w := range built.Warnings {
		fmt.Fprintf(stdout, "warning  %s\n", w)
	}
	for _, r := range built.Refused {
		fmt.Fprintf(stdout, "REFUSED  %s: %s\n", r.Task, r.Reason)
	}
	if len(built.Refused) > 0 {
		fmt.Fprintf(stderr, "tf2mcp check: %d allowlisted task(s) cannot be exposed\n", len(built.Refused))
		return 1
	}
	fmt.Fprintf(stdout, "%d tools, no problems\n", len(built.Tools))
	return 0
}
