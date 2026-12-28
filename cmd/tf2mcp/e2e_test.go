package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests drive run() in process, over stdio, with the stub `task` from
// testdata/bin on PATH. No real go-task, no sockets, no waiting.

const (
	fixtureCfg = "../../testdata/fixture/tf2mcp.toml"
	gatedCfg   = "../../testdata/fixture/tf2mcp-gated.toml"
)

func stubOnPath(t *testing.T) {
	t.Helper()
	bin, err := filepath.Abs("../../testdata/bin")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FLEET_READONLY", "")
	t.Setenv("TF2MCP_READONLY", "")
}

func runCLI(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = run(context.Background(), args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func req(id int, method, params string) string {
	if params == "" {
		params = "{}"
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": json.RawMessage(params)})
	return string(b) + "\n"
}

func call(id int, tool, argsJSON string) string {
	return req(id, "tools/call", `{"name":"`+tool+`","arguments":`+argsJSON+`}`)
}

// responses decodes the stdout lines, keyed by id.
func responses(t *testing.T, stdout string) map[float64]map[string]any {
	t.Helper()
	m := map[float64]map[string]any{}
	for _, l := range strings.Split(strings.TrimSpace(stdout), "\n") {
		var r map[string]any
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("stdout line is not JSON: %q", l)
		}
		id, _ := r["id"].(float64)
		m[id] = r
	}
	return m
}

func toolText(t *testing.T, r map[string]any) (text string, isErr bool) {
	t.Helper()
	res, ok := r["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result in %v", r)
	}
	isErr, _ = res["isError"].(bool)
	return res["content"].([]any)[0].(map[string]any)["text"].(string), isErr
}

func toolNames(t *testing.T, r map[string]any) []string {
	t.Helper()
	var names []string
	for _, x := range r["result"].(map[string]any)["tools"].([]any) {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	return names
}

func TestStdioEndToEnd(t *testing.T) {
	stubOnPath(t)
	in := req(1, "initialize", `{"protocolVersion":"2025-06-18"}`) +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		req(2, "tools/list", "") +
		call(3, "demo_status", `{}`) +
		call(4, "demo_echo", `{"NAME":"bob"}`) +
		call(5, "demo_deploy", `{"ENVV":"dev"}`) +
		call(6, "demo_deploy", `{"ENVV":"dev","dry_run":false}`) +
		call(7, "demo_echo", `{"NAME":"x; echo PWNED"}`) +
		call(8, "demo_echo", `{"NAME":"$(id)"}`) +
		call(9, "demo_deploy", `{"ENVV":"staging"}`) +
		call(10, "no_such_tool", `{}`) +
		call(11, "demo_wake", `{}`)
	code, stdout, stderr := runCLI(t, in, "serve", "--stdio", "--config", fixtureCfg)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	r := responses(t, stdout)
	if len(r) != 11 { // 12 messages, one was a notification
		t.Errorf("%d responses, want 11", len(r))
	}
	if v := r[1]["result"].(map[string]any)["protocolVersion"]; v != "2025-06-18" {
		t.Errorf("protocolVersion = %v", v)
	}
	if got := strings.Join(toolNames(t, r[2]), ","); got != "demo_status,demo_echo,demo_deploy" {
		t.Errorf("tools = %s", got)
	}

	// read
	if text, isErr := toolText(t, r[3]); isErr || !strings.Contains(text, `"ok":true`) || !strings.Contains(text, "stub ran") || !strings.Contains(text, "demo:status") {
		t.Errorf("read call: %s", text)
	}
	if text, _ := toolText(t, r[4]); !strings.Contains(text, `"mode":"read"`) {
		t.Errorf("echo call: %s", text)
	}
	// mutate: dry run by default, a real run only with dry_run:false
	text, isErr := toolText(t, r[5])
	if isErr || !strings.Contains(text, `"dry_run":true`) || !strings.Contains(text, "--dry demo:deploy") {
		t.Errorf("default mutate call must be a dry run: %s", text)
	}
	text, isErr = toolText(t, r[6])
	if isErr || !strings.Contains(text, `"dry_run":false`) || strings.Contains(text, "--dry") || !strings.Contains(text, "demo:deploy") {
		t.Errorf("dry_run:false call must really run: %s", text)
	}
	// injection and bad enum are rejected before any process starts
	for _, id := range []float64{7, 8, 9} {
		text, isErr := toolText(t, r[id])
		if !isErr || strings.Contains(text, "stub ran") || strings.Contains(text, "PWNED") {
			t.Errorf("id %v was not rejected: %s", id, text)
		}
	}
	for _, id := range []float64{10, 11} { // unknown tool, and a gate-refused task has no tool
		if e, _ := r[id]["error"].(map[string]any); e == nil || e["code"] != float64(-32602) {
			t.Errorf("id %v: %v", id, r[id])
		}
	}
}

func TestGateRefusedTaskIsAbsentFromList(t *testing.T) {
	stubOnPath(t)
	code, stdout, stderr := runCLI(t, req(1, "tools/list", ""), "serve", "--stdio", "--config", gatedCfg)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if got := strings.Join(toolNames(t, responses(t, stdout)[1]), ","); got != "demo_status" {
		t.Errorf("tools = %s", got)
	}
	if !strings.Contains(stderr, "task not exposed") || !strings.Contains(stderr, "agent-gate") {
		t.Errorf("refusal not logged to stderr: %s", stderr)
	}
	if strings.Contains(stdout, "agent-gate") {
		t.Error("log text leaked to stdout")
	}
}

func TestReadOnlyHidesMutators(t *testing.T) {
	stubOnPath(t)
	for name, tc := range map[string]struct {
		args []string
		env  map[string]string
	}{
		"flag":            {args: []string{"--read-only"}},
		"FLEET_READONLY":  {env: map[string]string{"FLEET_READONLY": "true"}},
		"TF2MCP_READONLY": {env: map[string]string{"TF2MCP_READONLY": "true"}},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			in := req(1, "tools/list", "") + call(2, "demo_deploy", `{"ENVV":"dev"}`)
			code, stdout, stderr := runCLI(t, in, append([]string{"serve", "--stdio", "--config", fixtureCfg}, tc.args...)...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			r := responses(t, stdout)
			if got := strings.Join(toolNames(t, r[1]), ","); got != "demo_status,demo_echo" {
				t.Errorf("tools = %s", got)
			}
			if e, _ := r[2]["error"].(map[string]any); e == nil || e["code"] != float64(-32602) {
				t.Errorf("mutate call: %v", r[2])
			}
		})
	}
}

func TestCheckCommand(t *testing.T) {
	stubOnPath(t)
	code, stdout, _ := runCLI(t, "", "check", "--config", fixtureCfg)
	if code != 0 || !strings.Contains(stdout, "3 tools, no problems") {
		t.Errorf("fixture: exit %d\n%s", code, stdout)
	}
	code, stdout, stderr := runCLI(t, "", "check", "--config", gatedCfg)
	if code != 1 {
		t.Errorf("gated: exit %d, want 1", code)
	}
	for _, task := range []string{"demo:wake", "demo:gated", "demo:gatedcase", "demo:wrapped"} {
		if !strings.Contains(stdout, "REFUSED  "+task+":") {
			t.Errorf("%s not reported as refused:\n%s", task, stdout)
		}
	}
	if !strings.Contains(stdout, "mentions agent-gate") || !strings.Contains(stdout, "no terminal") || !strings.Contains(stderr, "4 allowlisted") {
		t.Errorf("reason missing:\n%s\n%s", stdout, stderr)
	}
}

func TestCheckProblems(t *testing.T) {
	stubOnPath(t)
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("Taskfile.yml", "version: '3'\n\ntasks:\n  one:\n    requires:\n      vars: [NAME]\n    cmds:\n      - echo {{.NAME}}\n")
	for name, tc := range map[string]struct{ toml, want string }{
		"unknown task":      {"[[task]]\nname = \"nope\"\nmode = \"read\"\n", "not found"},
		"pattern mismatch":  {"[[task]]\nname = \"one\"\nmode = \"read\"\nvar_pattern = [\"OTHER=^a$\"]\n", "OTHER"},
		"free_text":         {"[[task]]\nname = \"one\"\nmode = \"mutate\"\nfree_text = [\"OTHER\"]\n", "OTHER"},
		"free_text on read": {"[[task]]\nname = \"one\"\nmode = \"read\"\nfree_text = [\"NAME\"]\n", "free_text requires mode"},
		"collision":         {"[[task]]\nname = \"one\"\nmode = \"read\"\n[[task]]\nname = \"one\"\nmode = \"read\"\n", "twice"},
	} {
		cfg := write("tf2mcp.toml", tc.toml)
		code, stdout, stderr := runCLI(t, "", "check", "--config", cfg)
		if code != 1 || !strings.Contains(stdout+stderr, tc.want) {
			t.Errorf("%s: exit %d\n%s%s", name, code, stdout, stderr)
		}
	}
	cfg := write("tf2mcp.toml", "[[task]]\nname = \"one\"\nmode = \"read\"\n")
	if code, stdout, _ := runCLI(t, "", "check", "--config", cfg); code != 0 {
		t.Errorf("good config: exit %d\n%s", code, stdout)
	}
}

func TestCheckDirOverride(t *testing.T) {
	stubOnPath(t)
	cfg := filepath.Join(t.TempDir(), "tf2mcp.toml")
	if err := os.WriteFile(cfg, []byte("[[task]]\nname = \"demo:status\"\nmode = \"read\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runCLI(t, "", "check", "--config", cfg); code != 1 {
		t.Errorf("no Taskfile next to the config: exit %d, want 1", code)
	}
	fixDir, err := filepath.Abs(filepath.Dir(fixtureCfg))
	if err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := runCLI(t, "", "check", "--config", cfg, "--dir", fixDir); code != 0 {
		t.Errorf("--dir fixture: exit %d\n%s%s", code, stdout, stderr)
	}
}

func TestCatalogCheck(t *testing.T) {
	stubOnPath(t)
	// The committed TOOLS.md must match the fixture.
	if code, stdout, stderr := runCLI(t, "", "catalog", "--config", fixtureCfg, "--check", "--out", "../../TOOLS.md"); code != 0 {
		t.Fatalf("committed TOOLS.md is stale: exit %d\n%s%s", code, stdout, stderr)
	}
	out := filepath.Join(t.TempDir(), "TOOLS.md")
	if code, _, _ := runCLI(t, "", "catalog", "--config", fixtureCfg, "--check", "--out", out); code != 1 {
		t.Errorf("missing file: exit %d, want 1", code)
	}
	if code, _, stderr := runCLI(t, "", "catalog", "--config", fixtureCfg, "--out", out); code != 0 {
		t.Fatalf("write: exit %d %s", code, stderr)
	}
	if code, _, stderr := runCLI(t, "", "catalog", "--config", fixtureCfg, "--check", "--out", out); code != 0 {
		t.Errorf("fresh file: exit %d %s", code, stderr)
	}
	b, _ := os.ReadFile(out)
	if err := os.WriteFile(out, bytes.Replace(b, []byte("Echo a name"), []byte("Echo a NAME"), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCLI(t, "", "catalog", "--config", fixtureCfg, "--check", "--out", out)
	if code != 1 || !strings.Contains(stderr, "stale") || !strings.Contains(stderr, "catalog --config") {
		t.Errorf("stale file: exit %d %s", code, stderr)
	}
	if code, stdout, _ := runCLI(t, "", "catalog", "--config", fixtureCfg); code != 0 || !strings.HasPrefix(stdout, "# Tools") {
		t.Errorf("stdout catalog: exit %d", code)
	}
}

func TestServeRefusesOpenBindWithoutToken(t *testing.T) {
	stubOnPath(t)
	t.Setenv("TF2MCP_TOKEN", "")
	for _, addr := range []string{"0.0.0.0:8787", ":8787", "192.0.2.1:8787"} {
		code, _, stderr := runCLI(t, "", "serve", "--config", fixtureCfg, "--http", addr)
		if code != 2 || !strings.Contains(stderr, "TF2MCP_TOKEN") {
			t.Errorf("%s: exit %d: %s", addr, code, stderr)
		}
	}
	if code, _, _ := runCLI(t, "", "serve", "--config", fixtureCfg, "--stdio", "--http", "127.0.0.1:1"); code != 2 {
		t.Errorf("--stdio with --http: exit %d", code)
	}
}

func TestVersionAndUsage(t *testing.T) {
	if code, out, _ := runCLI(t, "", "--version"); code != 0 || !strings.HasPrefix(out, "tf2mcp ") {
		t.Errorf("version: %d %q", code, out)
	}
	if code, _, _ := runCLI(t, ""); code != 2 {
		t.Errorf("no args: %d", code)
	}
	if code, _, _ := runCLI(t, "", "bogus"); code != 2 {
		t.Errorf("bogus: %d", code)
	}
	if code, _, _ := runCLI(t, "", "serve", "--config", "/nonexistent.toml", "--stdio"); code != 1 {
		t.Errorf("missing config: %d", code)
	}
}
