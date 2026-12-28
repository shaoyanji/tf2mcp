package tf2mcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- helpers ---------------------------------------------------------------

func fixtureDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.Abs(filepath.Join("testdata", "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// fixtureListing fabricates `task --list-all --json` output for the fixture,
// with real line numbers, so tests do not need go-task.
func fixtureListing(t *testing.T) string {
	t.Helper()
	dir := fixtureDir(t)
	path := filepath.Join(dir, "Taskfile.yml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	keyRe := regexp.MustCompile(`^  ([A-Za-z0-9:_-]+):\s*$`)
	var tasks []map[string]any
	var cur map[string]any
	for i, l := range strings.Split(string(b), "\n") {
		if m := keyRe.FindStringSubmatch(l); m != nil {
			cur = map[string]any{"name": m[1], "task": m[1], "desc": "", "summary": "", "aliases": []string{},
				"location": map[string]any{"line": i + 1, "column": 3, "taskfile": path}}
			tasks = append(tasks, cur)
		} else if cur != nil {
			if v, ok := strings.CutPrefix(l, "    desc: "); ok {
				cur["desc"] = v
			}
			if v, ok := strings.CutPrefix(l, "    summary: "); ok {
				cur["summary"] = v
			}
		}
	}
	out, _ := json.Marshal(map[string]any{"tasks": tasks, "location": path})
	return string(out)
}

func fixtureDiscovery(t *testing.T) *Discovery {
	t.Helper()
	d, err := parseListing(fixtureListing(t), fixtureDir(t))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type stubRunner struct {
	mu    sync.Mutex
	calls []ExecSpec
	fn    func(ExecSpec) (ExecResult, error)
}

func (s *stubRunner) run(ctx context.Context, spec ExecSpec) (ExecResult, error) {
	s.mu.Lock()
	s.calls = append(s.calls, spec)
	fn := s.fn
	s.mu.Unlock()
	if fn != nil {
		return fn(spec)
	}
	return ExecResult{Output: "ok\n"}, nil
}

func (s *stubRunner) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func mustAllowlist(t *testing.T, src string) *Allowlist {
	t.Helper()
	al, err := ParseAllowlist(src)
	if err != nil {
		t.Fatal(err)
	}
	return al
}

func build(t *testing.T, src string, opts Options) (map[string]Tool, *Built) {
	t.Helper()
	b, err := Build(mustAllowlist(t, src), fixtureDiscovery(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]Tool{}
	for _, tl := range b.Tools {
		m[tl.Name] = tl
	}
	return m, b
}

const demoAllowlist = `
[[task]]
name = "demo:status"
mode = "read"
[[task]]
name = "demo:echo"
mode = "read"
[[task]]
name = "demo:deploy"
mode = "mutate"
[[task]]
name = "demo:pair"
mode = "read"
[[task]]
name = "demo:blockenum"
mode = "read"
`

func args(kv ...string) json.RawMessage {
	m := map[string]any{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return b
}

// ---- allowlist -------------------------------------------------------------

func TestParseAllowlistGood(t *testing.T) {
	al := mustAllowlist(t, `
# comment
[server]
taskfile = "Taskfile.yml"   # trailing comment
dir = "/srv/x"
timeout = "90s"
max_output = 1000
pass_env = ["FOO", 'BAR',
  "BAZ",   # multi-line array
]
audit_log = "/tmp/a.log"

[[task]]
name = "a:b:c"
mode = "mutate"
free_text = ["Q"]
var_pattern = ["Q=[a-z ]+"]
description = "has # hash and \"quotes\""

[[task]]
name = "x"
mode = "mutate"
tool = "do_x"
`)
	s := al.Server
	if s.Dir != "/srv/x" || s.Timeout != 90*time.Second || s.MaxOutput != 1000 || s.AuditLog != "/tmp/a.log" ||
		strings.Join(s.PassEnv, ",") != "FOO,BAR,BAZ" {
		t.Fatalf("server = %+v", s)
	}
	if len(al.Tasks) != 2 || al.Tasks[0].Description != `has # hash and "quotes"` || al.Tasks[1].Tool != "do_x" {
		t.Fatalf("tasks = %+v", al.Tasks)
	}
	d := mustAllowlist(t, "")
	if d.Server.Timeout != 60*time.Second || d.Server.MaxOutput != 65536 || d.Server.Taskfile != "Taskfile.yml" || d.Server.Dir != "." {
		t.Fatalf("defaults = %+v", d.Server)
	}
	if mustAllowlist(t, "[server]\ntimeout = 30\n").Server.Timeout != 30*time.Second {
		t.Fatal("integer timeout should mean seconds")
	}
}

func TestParseAllowlistBad(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"unknown server key", "[server]\nbogus = 1\n", "line 2: unknown key"},
		{"unknown task key", "[[task]]\nname = \"a\"\nmode = \"read\"\nx = 1\n", "line 4: unknown key"},
		{"unknown table", "[nope]\n", "line 1: unknown table"},
		{"key outside table", "a = 1\n", "line 1: key \"a\" outside"},
		{"duplicate key", "[server]\ndir = \"a\"\ndir = \"b\"\n", "line 3: duplicate key"},
		{"duplicate server", "[server]\n[server]\n", "line 2: duplicate [server]"},
		{"wrong type", "[server]\nmax_output = \"x\"\n", "line 2: max_output must be an integer"},
		{"unterminated string", "[server]\ndir = \"abc\n", "line 2: unterminated string"},
		{"unterminated array", "[server]\npass_env = [\"A\",\n", "unterminated array"},
		{"non-string array", "[server]\npass_env = [1]\n", "line 2: arrays may only contain strings"},
		{"float", "[server]\nmax_output = 1.5\n", "line 2: unsupported value"},
		{"missing equals", "[server]\njunk\n", "line 2: expected key = value"},
		{"bad escape", "[server]\ndir = \"a\\q\"\n", "line 2: unsupported escape"},
		{"timeout too big", "[server]\ntimeout = \"11m\"\n", "timeout must be"},
		{"bad max_output", "[server]\nmax_output = 0\n", "max_output must be"},
		{"pass_env gate marker", "[server]\npass_env = [\"AGENT_SESSION\"]\n", "cannot be passed through"},
		{"missing name", "\n[[task]]\nmode = \"read\"\n", "line 2: [[task]] name is required"},
		{"bad mode", "[[task]]\nname = \"a\"\nmode = \"write\"\n", "line 1: [[task]] a: mode must be"},
		{"missing mode", "[[task]]\nname = \"a\"\n", "mode must be"},
		{"duplicate task", "[[task]]\nname = \"a\"\nmode = \"read\"\n[[task]]\nname = \"a\"\nmode = \"read\"\n", "line 4: [[task]] a is listed twice (first at line 1)"},
		{"collision", "[[task]]\nname = \"a:b\"\nmode = \"read\"\n[[task]]\nname = \"a_b\"\nmode = \"read\"\n", "collides with task a:b"},
		{"override collision", "[[task]]\nname = \"a\"\nmode = \"read\"\n[[task]]\nname = \"b\"\nmode = \"read\"\ntool = \"a\"\n", "collides"},
		{"name too long", "[[task]]\nname = \"" + strings.Repeat("x", 70) + "\"\nmode = \"read\"\n", "needs\n"},
		{"bad tool", "[[task]]\nname = \"a\"\nmode = \"read\"\ntool = \"a b\"\n", "tool \"a b\""},
		{"free_text on read", "[[task]]\nname = \"a\"\nmode = \"read\"\nfree_text = [\"Q\"]\n", "free_text requires mode"},
		{"bad var_pattern", "[[task]]\nname = \"a\"\nmode = \"read\"\nvar_pattern = [\"Q\"]\n", "must look like VAR=regex"},
		{"bad regex", "[[task]]\nname = \"a\"\nmode = \"read\"\nvar_pattern = [\"Q=(\"]\n", "var_pattern for Q"},
		{"shell in name", "[[task]]\nname = \"a;b\"\nmode = \"read\"\n", "exact go-task name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseAllowlist(c.src)
			if err == nil {
				t.Fatal("expected an error")
			}
			want := strings.TrimSuffix(c.want, "\n")
			if c.want == "needs\n" {
				want = "tool ="
			}
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q does not contain %q", err, want)
			}
		})
	}
}

func TestToolName(t *testing.T) {
	for in, want := range map[string]string{"a:b:c": "a_b_c", "x.y/z": "x_y_z", "ok-name_1": "ok-name_1"} {
		if got, err := ToolName(in); err != nil || got != want {
			t.Errorf("ToolName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ToolName(strings.Repeat("a", 65)); err == nil {
		t.Error("expected error for 65 chars")
	}
}

// ---- scanner ---------------------------------------------------------------

func TestScanRequires(t *testing.T) {
	d := fixtureDiscovery(t)
	get := func(name string) *TaskInfo {
		t.Helper()
		in, err := d.Inspect(name)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	flat := func(in *TaskInfo) string {
		var p []string
		for _, v := range in.Vars {
			s := v.Name
			if len(v.Enum) > 0 {
				s += "[" + strings.Join(v.Enum, "|") + "]"
			}
			p = append(p, s)
		}
		return strings.Join(p, ",")
	}
	for name, want := range map[string]string{
		"demo:status":    "",
		"demo:echo":      "NAME",
		"demo:pair":      "A,B",
		"demo:deploy":    "ENVV[dev|prod]",
		"demo:blockenum": "LEVEL[low|high],PLAIN",
	} {
		if got := flat(get(name)); got != want {
			t.Errorf("%s vars = %q, want %q", name, got, want)
		}
	}
	// the scan stops at the next sibling task
	if strings.Contains(get("demo:echo").Body, "demo:deploy") {
		t.Error("body of demo:echo leaks into the next task")
	}
	if refs := get("demo:wrapped").Refs; len(refs) != 1 || refs[0] != "demo:wake" {
		t.Errorf("refs = %v", refs)
	}
	if refs := get("demo:depends").Refs; len(refs) != 1 || refs[0] != "demo:wake" {
		t.Errorf("deps refs = %v", refs)
	}
}

func TestScanRequiresShapes(t *testing.T) {
	body := func(s string) []string { return strings.Split(s, "\n") }
	vars, warns := parseRequires(body(`    requires:
      vars: [A, {name: B, enum: [x, y]}, "C"]`), "t")
	if len(vars) != 3 || vars[1].Name != "B" || strings.Join(vars[1].Enum, ",") != "x,y" || vars[2].Name != "C" || len(warns) != 0 {
		t.Errorf("flow: %+v %v", vars, warns)
	}
	vars, warns = parseRequires(body(`    requires:
      vars:
        - name: E
          enum:
            ref: .LIST`), "t")
	if len(vars) != 1 || len(vars[0].Enum) != 0 || len(warns) == 0 {
		t.Errorf("ref: %+v %v", vars, warns)
	}
	vars, _ = parseRequires(body(`    requires:
      vars:
      - A
      - B
    cmds: [x]`), "t")
	if len(vars) != 2 {
		t.Errorf("same-indent list: %+v", vars)
	}
}

func TestGateRefusal(t *testing.T) {
	d := fixtureDiscovery(t)
	for name, wantSub := range map[string]string{
		"demo:wake": "demo:wake",
		// The shapes real repos use: `bash scripts/task/lib/agent-gate.sh <task> "<cmd>"`
		// as the first cmd, and the same call inside a case on CLI flags.
		"demo:gated":     "demo:gated",
		"demo:gatedcase": "demo:gatedcase",
		"demo:wrapped":   "calls task demo:wake",
		"demo:depends":   "calls task demo:wake",
		"demo:viascript": "run-thing.sh",
	} {
		why, gated := d.GateRefusal(name)
		if !gated {
			t.Errorf("%s should be refused", name)
			continue
		}
		if !strings.Contains(why, wantSub) || !strings.Contains(why, "no terminal") {
			t.Errorf("%s reason = %q", name, why)
		}
	}
	for _, name := range []string{"demo:status", "demo:echo", "demo:deploy"} {
		if why, gated := d.GateRefusal(name); gated {
			t.Errorf("%s should not be gated: %s", name, why)
		}
	}
}

func TestBuildRefusesGatedAndMissing(t *testing.T) {
	tools, b := build(t, `
[[task]]
name = "demo:wake"
mode = "read"
[[task]]
name = "demo:viascript"
mode = "read"
[[task]]
name = "demo:nope"
mode = "read"
[[task]]
name = "demo:status"
mode = "read"
`, Options{})
	if len(tools) != 1 || tools["demo_status"].Name == "" {
		t.Fatalf("tools = %v", tools)
	}
	if len(b.Refused) != 3 {
		t.Fatalf("refused = %+v", b.Refused)
	}
}

// ---- schema ----------------------------------------------------------------

func TestSchemaGeneration(t *testing.T) {
	tools, _ := build(t, demoAllowlist, Options{})
	raw, _ := json.Marshal(tools["demo_deploy"].InputSchema)
	var s struct {
		Type       string                    `json:"type"`
		Required   []string                  `json:"required"`
		Extra      bool                      `json:"additionalProperties"`
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	if s.Type != "object" || s.Extra || len(s.Required) != 1 || s.Required[0] != "ENVV" {
		t.Fatalf("schema = %s", raw)
	}
	if enum, _ := s.Properties["ENVV"]["enum"].([]any); len(enum) != 2 {
		t.Errorf("enum missing: %s", raw)
	}
	if s.Properties["ENVV"]["maxLength"] != float64(256) {
		t.Errorf("maxLength missing: %s", raw)
	}
	if dr := s.Properties["dry_run"]; dr["type"] != "boolean" || dr["default"] != true {
		t.Errorf("dry_run = %v", dr)
	}
	d := tools["demo_deploy"].Description
	if !strings.HasPrefix(d, "Deploy to an environment") || !strings.Contains(d, "Mode: mutate (dry_run defaults to true;") {
		t.Errorf("description = %q", d)
	}
	echo := tools["demo_echo"]
	if _, ok := echo.InputSchema["properties"].(map[string]any)["dry_run"]; ok {
		t.Error("read tool must not have dry_run")
	}
	if want := "Echo a name\nPrints a greeting for NAME.\nMode: read"; echo.Description != want {
		t.Errorf("description = %q, want %q", echo.Description, want)
	}
	status, _ := json.Marshal(tools["demo_status"].InputSchema)
	if strings.Contains(string(status), "required") {
		t.Errorf("no-arg tool should have no required list: %s", status)
	}
}

// ---- validation and execution ---------------------------------------------

func TestInjectionRejectedBeforeAnyProcess(t *testing.T) {
	sr := &stubRunner{}
	tools, _ := build(t, demoAllowlist, Options{Runner: sr.run})
	echo, deploy := tools["demo_echo"], tools["demo_deploy"]
	bad := map[string]json.RawMessage{
		"semicolon":       args("NAME", "x; rm -rf /"),
		"subshell":        args("NAME", `"$(id)`),
		"backtick":        args("NAME", "`id`"),
		"quote":           args("NAME", `a"b`),
		"space":           args("NAME", "a b"),
		"newline":         args("NAME", "a\nb"),
		"cr":              args("NAME", "a\rb"),
		"nul":             args("NAME", "a\x00b"),
		"tab":             args("NAME", "a\tb"),
		"line separator":  args("NAME", "a\u2028b"),
		"too long":        args("NAME", strings.Repeat("a", 257)),
		"empty":           args("NAME", ""),
		"unknown arg":     args("NAME", "x", "OTHER", "y"),
		"missing arg":     args(),
		"null args":       json.RawMessage("null"),
		"not an object":   json.RawMessage(`["x"]`),
		"non-string":      json.RawMessage(`{"NAME": 5}`),
		"dry_run on read": args("NAME", "x", "dry_run", "false"),
	}
	for name, a := range bad {
		if _, err := echo.Run(context.Background(), a); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := deploy.Run(context.Background(), args("ENVV", "staging")); err == nil || !strings.Contains(err.Error(), "dev, prod") {
		t.Errorf("bad enum: %v", err)
	}
	if _, err := deploy.Run(context.Background(), json.RawMessage(`{"ENVV":"dev","dry_run":"no"}`)); err == nil {
		t.Error("string dry_run should be rejected")
	}
	if _, err := deploy.Run(context.Background(), args("ENVV", "dev; id")); err == nil {
		t.Error("enum must reject payload")
	}
	if sr.count() != 0 {
		t.Fatalf("runner was called %d times for rejected input", sr.count())
	}
	// the error never echoes the value
	_, err := echo.Run(context.Background(), args("NAME", "x;SECRETVALUE"))
	if err == nil || strings.Contains(err.Error(), "SECRETVALUE") {
		t.Errorf("error leaks the value: %v", err)
	}
}

func TestFreeTextAndVarPattern(t *testing.T) {
	sr := &stubRunner{}
	tools, _ := build(t, `
[[task]]
name = "demo:echo"
mode = "mutate"
free_text = ["NAME"]
[[task]]
name = "demo:pair"
mode = "read"
var_pattern = ["A=[0-9]+", "B=[a-z]+"]
`, Options{Runner: sr.run})
	ctx := context.Background()
	// free_text forces mutate classification: dry_run defaults on, so
	// the first call renders commands without running them for real.
	res, err := tools["demo_echo"].Run(ctx, args("NAME", "hello, world: it's fine"))
	if err != nil {
		t.Errorf("free text: %v", err)
	}
	if !res.DryRun || res.Mode != "mutate" {
		t.Errorf("free_text tool must be mutate with dry_run default, got mode=%q dry=%v", res.Mode, res.DryRun)
	}
	if _, err := tools["demo_echo"].Run(ctx, args("NAME", "a\nb")); err == nil {
		t.Error("free text must still reject newlines")
	}
	if _, err := tools["demo_pair"].Run(ctx, args("A", "12", "B", "abc")); err != nil {
		t.Errorf("pattern: %v", err)
	}
	if _, err := tools["demo_pair"].Run(ctx, args("A", "12x", "B", "abc")); err == nil {
		t.Error("pattern must be anchored")
	}
	if n := sr.count(); n != 2 {
		t.Errorf("runner calls = %d, want 2", n)
	}
}

func TestReadToolRuns(t *testing.T) {
	t.Setenv("TF2MCP_TEST_SECRET", "leak")
	sr := &stubRunner{fn: func(ExecSpec) (ExecResult, error) { return ExecResult{Output: "hi\n"}, nil }}
	tools, _ := build(t, "[server]\npass_env = [\"TF2MCP_TEST_PASS\"]\n"+demoAllowlist, Options{Runner: sr.run, TaskBin: "mytask"})
	t.Setenv("TF2MCP_TEST_PASS", "yes")
	res, err := tools["demo_echo"].Run(context.Background(), args("NAME", "bob"))
	if err != nil || !res.OK || res.Output != "hi\n" || res.Task != "demo:echo" || res.Mode != "read" || res.DryRun {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	c := sr.calls[0]
	if c.Bin != "mytask" || c.Dir != fixtureDir(t) {
		t.Errorf("spec = %+v", c)
	}
	if got := strings.Join(c.Args, " "); !strings.HasSuffix(got, "demo:echo") || strings.Contains(got, "bob") || strings.Contains(got, "--dry") {
		t.Errorf("args = %q (value must not be in argv)", got)
	}
	env := strings.Join(c.Env, "\n")
	for _, want := range []string{"NAME=bob", "AGENT_SESSION=tf2mcp", "TF2MCP=1", "TERM=dumb", "TF2MCP_TEST_PASS=yes"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %s: %v", want, c.Env)
		}
	}
	if strings.Contains(env, "TF2MCP_TEST_SECRET") {
		t.Error("unlisted parent env leaked into the child")
	}
}

func TestMutateDefaultsToDryRun(t *testing.T) {
	sr := &stubRunner{}
	tools, _ := build(t, demoAllowlist, Options{Runner: sr.run})
	res, err := tools["demo_deploy"].Run(context.Background(), args("ENVV", "dev"))
	if err != nil || !res.DryRun {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if got := sr.calls[0].Args; got[len(got)-2] != "--dry" || got[len(got)-1] != "demo:deploy" {
		t.Errorf("args = %v", got)
	}
	if _, err := tools["demo_deploy"].Run(context.Background(), json.RawMessage(`{"ENVV":"dev","dry_run":false}`)); err != nil {
		t.Fatal(err)
	}
	if got := sr.calls[1].Args; got[len(got)-1] != "demo:deploy" || strings.Contains(strings.Join(got, " "), "--dry") {
		t.Errorf("real run args = %v", got)
	}
}

func TestReadOnlyHidesMutate(t *testing.T) {
	tools, b := build(t, demoAllowlist, Options{ReadOnly: true})
	if _, ok := tools["demo_deploy"]; ok {
		t.Error("mutate tool present in read-only mode")
	}
	if len(tools) != 4 || len(b.Refused) != 0 {
		t.Errorf("tools = %d refused = %v", len(tools), b.Refused)
	}
}

func TestFreeTextHiddenInReadOnly(t *testing.T) {
	// free_text tools are mutate, so --read-only removes them entirely:
	// a value that can inject shell text is never listed as read-only.
	sr := &stubRunner{}
	tools, _ := build(t, `
[[task]]
name = "demo:echo"
mode = "mutate"
free_text = ["NAME"]
[[task]]
name = "demo:status"
mode = "read"
`, Options{Runner: sr.run, ReadOnly: true})
	if _, ok := tools["demo_echo"]; ok {
		t.Error("free_text tool present in read-only mode")
	}
	if _, ok := tools["demo_status"]; !ok {
		t.Error("plain read tool missing in read-only mode")
	}
}

func TestSingleFlight(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	sr := &stubRunner{fn: func(s ExecSpec) (ExecResult, error) {
		if strings.Contains(strings.Join(s.Args, " "), "demo:echo") {
			once.Do(func() { close(started) })
			<-release
		}
		return ExecResult{}, nil
	}}
	tools, _ := build(t, demoAllowlist, Options{Runner: sr.run})
	done := make(chan error, 1)
	go func() {
		_, err := tools["demo_echo"].Run(context.Background(), args("NAME", "a"))
		done <- err
	}()
	<-started
	if _, err := tools["demo_echo"].Run(context.Background(), args("NAME", "b")); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("second call: %v", err)
	}
	if _, err := tools["demo_status"].Run(context.Background(), nil); err != nil {
		t.Errorf("a different task should run: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := tools["demo_echo"].Run(context.Background(), args("NAME", "c")); err != nil {
		t.Errorf("after release: %v", err)
	}
}

func TestOneMutateAtATime(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	sr := &stubRunner{fn: func(s ExecSpec) (ExecResult, error) {
		if strings.Contains(strings.Join(s.Args, " "), "demo:deploy") && !strings.Contains(strings.Join(s.Args, " "), "--dry") {
			close(started)
			<-release
		}
		return ExecResult{}, nil
	}}
	tools, _ := build(t, demoAllowlist+"\n[[task]]\nname = \"demo:big\"\nmode = \"mutate\"\n", Options{Runner: sr.run})
	done := make(chan error, 1)
	go func() {
		_, err := tools["demo_deploy"].Run(context.Background(), json.RawMessage(`{"ENVV":"dev","dry_run":false}`))
		done <- err
	}()
	<-started
	if _, err := tools["demo_big"].Run(context.Background(), json.RawMessage(`{"dry_run":false}`)); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("concurrent mutate: %v", err)
	}
	if _, err := tools["demo_big"].Run(context.Background(), nil); err != nil {
		t.Errorf("dry run should not be blocked: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func stubBinRunner(t *testing.T, srvExtra, task string) Tool {
	t.Helper()
	bin, _ := filepath.Abs(filepath.Join("testdata", "bin", "task"))
	tools, _ := build(t, "[server]\n"+srvExtra+"\n[[task]]\nname = \""+task+"\"\nmode = \"read\"\n", Options{TaskBin: bin})
	for _, tl := range tools {
		return tl
	}
	t.Fatal("no tool built")
	return Tool{}
}

func TestOutputCap(t *testing.T) {
	tl := stubBinRunner(t, "max_output = 500", "demo:big")
	res, err := tl.Run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || !res.OK || len(res.Output) > 500+100 || !strings.Contains(res.Output, "output truncated at 500 bytes") {
		t.Errorf("truncated=%v ok=%v len=%d tail=%q", res.Truncated, res.OK, len(res.Output), res.Output[max(0, len(res.Output)-80):])
	}
}

// A secret that straddles max_output must be redacted before the cut, so no
// prefix of it survives.
func TestRedactBeforeOutputCap(t *testing.T) {
	const capN = 500
	secret := "SuperSecretValue1234567890"
	for _, tc := range []struct{ name, line, gone string }{
		{"unquoted", "token=" + secret, "SuperS"},
		{"bearer", "Authorization: Bearer " + secret, "SuperS"},
		{"quoted", `"api_key": "` + secret + `"`, "SuperS"},
		{"prefix", "ghp_" + strings.Repeat("Ab1", 12), "ghp_"},
	} {
		// Put the cut at every offset inside the secret line.
		for off := 1; off < len(tc.line); off += 3 {
			pad := strings.Repeat("x", capN-off-1) + " "
			full := pad + tc.line + "\n" + strings.Repeat("y", 100)
			var asked int
			sr := &stubRunner{fn: func(spec ExecSpec) (ExecResult, error) {
				asked = spec.MaxOutput
				return ExecResult{Output: full}, nil // like a runner with a generous cap
			}}
			tools, _ := build(t, "[server]\nmax_output = 500\n"+demoAllowlist, Options{Runner: sr.run})
			res, err := tools["demo_status"].Run(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if asked <= capN {
				t.Fatalf("runner cap %d leaves no room to redact before cutting", asked)
			}
			if !res.Truncated || len(res.Output) > capN+100 {
				t.Fatalf("%s off=%d: truncated=%v len=%d", tc.name, off, res.Truncated, len(res.Output))
			}
			if strings.Contains(res.Output, tc.gone) {
				t.Fatalf("%s off=%d: secret prefix leaked: %q", tc.name, off, res.Output[capN-off-6:])
			}
		}
	}
}

func TestRedactUnterminatedQuote(t *testing.T) {
	got := DefaultRedact(`x password: "hunter2hunter2 and more`)
	if strings.Contains(got, "hunter2") {
		t.Errorf("got %q", got)
	}
}

func TestTimeoutKillsProcessGroup(t *testing.T) {
	tl := stubBinRunner(t, "timeout = \"500ms\"", "demo:slow")
	start := time.Now()
	res, err := tl.Run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.ExitCode != -1 || !strings.Contains(res.Output, "timed out") {
		t.Errorf("res = %+v", res)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("took %s; the sleeping child was not killed", time.Since(start))
	}
}

func TestChildEnvIsMinimal(t *testing.T) {
	t.Setenv("TF2MCP_TEST_SECRET", "leak")
	bin, _ := filepath.Abs(filepath.Join("testdata", "bin", "task"))
	// The stub prints its environment for demo:env.
	tools, _ := build(t, "[[task]]\nname = \"demo:env\"\nmode = \"read\"\n", Options{TaskBin: bin})
	res, err := tools["demo_env"].Run(context.Background(), args("NAME", "bob"))
	if err != nil || !res.OK {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	for _, want := range []string{"NAME=bob", "AGENT_SESSION=tf2mcp", "TF2MCP=1", "TERM=dumb"} {
		if !strings.Contains(res.Output, want+"\n") {
			t.Errorf("child env lacks %s:\n%s", want, res.Output)
		}
	}
	if strings.Contains(res.Output, "TF2MCP_TEST_SECRET") {
		t.Error("parent env leaked")
	}
}

// ---- redaction and audit ---------------------------------------------------

func TestRedact(t *testing.T) {
	ghp := "ghp_" + strings.Repeat("a1", 15)
	for in, gone := range map[string]string{
		"Authorization: Bearer abc.def-123":               "abc.def-123",
		"token = s3cr3tvalue":                             "s3cr3tvalue",
		"PASSWORD=hunter2hunter2":                         "hunter2hunter2",
		`{"api_key": "AbCdEf0123456789"}`:                 "AbCdEf0123456789",
		"MY_SECRET_KEY: " + strings.Repeat("deadbeef", 8): "deadbeef",
		"x " + ghp + " y":                                 ghp,
		"github_pat_" + strings.Repeat("Z9", 15):          "Z9Z9Z9",
		"key sk-" + strings.Repeat("q", 24):               "qqqqqq",
		"AGE-SECRET-KEY-1ABCDEFGHJKLMNPQRSTUVWXYZ0123456": "1ABCDEF",
	} {
		if got := DefaultRedact(in); strings.Contains(got, gone) || !strings.Contains(got, "<redacted>") {
			t.Errorf("DefaultRedact(%q) = %q", in, got)
		}
	}
	if got := DefaultRedact("plain output, nothing to see"); got != "plain output, nothing to see" {
		t.Errorf("changed: %q", got)
	}
}

func TestRedactAppliesToOutputAndErrors(t *testing.T) {
	sr := &stubRunner{fn: func(ExecSpec) (ExecResult, error) { return ExecResult{Output: "token=abcdefgh1234\n"}, nil }}
	tools, _ := build(t, demoAllowlist, Options{Runner: sr.run})
	res, _ := tools["demo_status"].Run(context.Background(), nil)
	if strings.Contains(res.Output, "abcdefgh1234") {
		t.Errorf("output not redacted: %q", res.Output)
	}
	sr.fn = func(ExecSpec) (ExecResult, error) { return ExecResult{}, os.ErrNotExist }
	_, err := tools["demo_status"].Run(context.Background(), nil)
	if err == nil {
		t.Fatal("expected start error")
	}
	custom, _ := build(t, demoAllowlist, Options{Runner: sr.run, Redact: func(s string) string { return "CUSTOM" }})
	if _, err := custom["demo_status"].Run(context.Background(), nil); err == nil || err.Error() != "CUSTOM" {
		t.Errorf("custom redactor not used for errors: %v", err)
	}
}

func TestAudit(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "audit.log")
	var hooked []AuditEntry
	sr := &stubRunner{}
	tools, _ := build(t, "[server]\naudit_log = \""+logPath+"\"\n"+demoAllowlist,
		Options{Runner: sr.run, Audit: func(e AuditEntry) { hooked = append(hooked, e) }})
	ctx := WithCaller(context.Background(), "tester")
	if _, err := tools["demo_echo"].Run(ctx, args("NAME", "sekrit-value")); err != nil {
		t.Fatal(err)
	}
	tools["demo_echo"].Run(ctx, args("NAME", "bad value")) // rejected, still audited
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sekrit-value") || strings.Contains(string(b), "bad value") {
		t.Fatalf("audit log contains a value: %s", b)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || len(hooked) != 2 {
		t.Fatalf("lines = %d hooked = %d", len(lines), len(hooked))
	}
	var e AuditEntry
	if err := json.Unmarshal([]byte(lines[0]), &e); err != nil {
		t.Fatal(err)
	}
	if e.Tool != "demo_echo" || e.Task != "demo:echo" || e.Mode != "read" || e.Caller != "tester" || e.ExitCode != 0 ||
		len(e.Args) != 1 || e.Args[0].Name != "NAME" || len(e.Args[0].SHA256) != 12 || e.Time == "" {
		t.Errorf("entry = %+v", e)
	}
	if hooked[1].Error == "" || hooked[1].ExitCode != -1 {
		t.Errorf("rejected call entry = %+v", hooked[1])
	}
}

// ---- optional integration with real go-task --------------------------------

func TestIntegrationRealTask(t *testing.T) {
	if _, err := exec.LookPath("task"); err != nil {
		t.Skip("task not on PATH")
	}
	al, err := LoadAllowlist(filepath.Join("testdata", "fixture", "tf2mcp.toml"))
	if err != nil {
		t.Fatal(err)
	}
	al.Server.Dir = fixtureDir(t)
	al.Tasks = append(al.Tasks, TaskEntry{Name: "demo:wake", Mode: ModeRead}, TaskEntry{Name: "demo:viascript", Mode: ModeRead})
	ctx := context.Background()
	d, err := Discover(ctx, al.Server, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Lookup("demo:deploy"); !ok {
		t.Fatalf("demo:deploy not listed: %d tasks", len(d.Tasks))
	}
	b, err := Build(al, d, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Refused) != 2 {
		t.Errorf("refused = %+v", b.Refused)
	}
	tools := map[string]Tool{}
	for _, tl := range b.Tools {
		tools[tl.Name] = tl
	}
	res, err := tools["demo_status"].Run(ctx, nil)
	if err != nil || !res.OK || !strings.Contains(res.Output, "status ok") {
		t.Fatalf("status: %+v %v", res, err)
	}
	res, err = tools["demo_echo"].Run(ctx, args("NAME", "bob"))
	if err != nil || !res.OK || !strings.Contains(res.Output, "hello bob") {
		t.Fatalf("echo: %+v %v", res, err)
	}
	// dry run: the rendered command is shown, the command itself did not run
	res, err = tools["demo_deploy"].Run(ctx, args("ENVV", "dev"))
	if err != nil || !res.OK || !res.DryRun || !strings.Contains(res.Output, `echo "deploying to dev"`) {
		t.Fatalf("dry run: %+v %v", res, err)
	}
	for _, l := range strings.Split(res.Output, "\n") {
		if strings.TrimSpace(l) == "deploying to dev" {
			t.Fatalf("dry run executed the command:\n%s", res.Output)
		}
	}
	res, err = tools["demo_deploy"].Run(ctx, json.RawMessage(`{"ENVV":"dev","dry_run":false}`))
	if err != nil || !res.OK || res.DryRun || !strings.Contains(res.Output, "deploying to dev") {
		t.Fatalf("real run: %+v %v", res, err)
	}
}
