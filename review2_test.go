package tf2mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gateDiscovery builds a Discovery over a temp dir holding one Taskfile with
// the given body (task t) plus extra files (relative path -> content; a nil
// entry creates a directory, which cannot be read as a file).
func gateDiscovery(t *testing.T, body string, files map[string]*string) *Discovery {
	t.Helper()
	dir := t.TempDir()
	tf := filepath.Join(dir, "Taskfile.yml")
	if err := os.WriteFile(tf, []byte("version: '3'\ntasks:\n  t:\n    cmds:\n      - "+body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for rel, c := range files {
		p := filepath.Join(dir, rel)
		if c == nil {
			if err := os.MkdirAll(p, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(*c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	listing, _ := json.Marshal(map[string]any{"location": tf, "tasks": []map[string]any{{
		"name": "t", "task": "t", "aliases": []string{},
		"location": map[string]any{"line": 3, "column": 3, "taskfile": tf}}}})
	d, err := parseListing(string(listing), dir)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestGateScanFollowsNonScriptsPaths(t *testing.T) {
	gated := "bash agent-gate.sh x\n"
	for name, body := range map[string]string{
		"dot slash": "./run.sh",
		"tools dir": "bash tools/run.sh",
		"bare":      "bash run.sh",
	} {
		rel := strings.TrimPrefix(strings.Fields(body)[len(strings.Fields(body))-1], "./")
		d := gateDiscovery(t, body, map[string]*string{rel: &gated})
		why, refused := d.GateRefusal("t")
		if !refused || !strings.Contains(why, "agent-gate") {
			t.Errorf("%s: want refusal, got %q %v", name, why, refused)
		}
	}
	clean := "echo hi\n"
	d := gateDiscovery(t, "bash tools/run.sh", map[string]*string{"tools/run.sh": &clean})
	if why, refused := d.GateRefusal("t"); refused {
		t.Errorf("clean script refused: %s", why)
	}
}

func TestGateScanFailsClosedOnUnreadableScript(t *testing.T) {
	// a directory named like a script: it exists, so skipping it silently
	// would fail open
	d := gateDiscovery(t, "bash tools/run.sh", map[string]*string{"tools/run.sh": nil})
	why, refused := d.GateRefusal("t")
	if !refused || !strings.Contains(why, "could not inspect") {
		t.Errorf("unreadable script must be refused, got %q %v", why, refused)
	}
	// a name that resolves to no file is just a string
	d = gateDiscovery(t, "echo see docs/missing.sh", nil)
	if why, refused := d.GateRefusal("t"); refused {
		t.Errorf("missing file refused: %s", why)
	}
}

func TestGateRefusalNamesTheHeuristicLimit(t *testing.T) {
	d := fixtureDiscovery(t)
	why, _ := d.GateRefusal("demo:wake")
	if !strings.Contains(why, "AGENT_SESSION") || !strings.Contains(why, "text scan") {
		t.Errorf("reason should state the scan limit: %q", why)
	}
}

func TestDefaultCharsetRejectsOptionAndTraversalShapes(t *testing.T) {
	sr := &stubRunner{}
	tools, _ := build(t, demoAllowlist, Options{Runner: sr.run})
	echo := tools["demo_echo"]
	for _, v := range []string{"-rf", "--force", "-", "..", "../etc", "a/../b", "a/.."} {
		if _, err := echo.Run(context.Background(), args("NAME", v)); err == nil {
			t.Errorf("%q should be rejected", v)
		}
	}
	for _, v := range []string{"a-b", "a..b", "./x", "a/b.c", "x-"} {
		if _, err := echo.Run(context.Background(), args("NAME", v)); err != nil {
			t.Errorf("%q should be accepted: %v", v, err)
		}
	}
	// var_pattern is the opt-in
	tools, _ = build(t, `
[[task]]
name = "demo:echo"
mode = "read"
var_pattern = ["NAME=^[a-z-]+$"]
`, Options{Runner: sr.run})
	if _, err := tools["demo_echo"].Run(context.Background(), args("NAME", "-v")); err != nil {
		t.Errorf("var_pattern should allow a leading dash: %v", err)
	}
}

func TestRealMutationSurvivesCallerCancel(t *testing.T) {
	var sawErr error
	sr := &stubRunner{fn: func(ExecSpec) (ExecResult, error) { return ExecResult{}, nil }}
	run := func(ctx context.Context, spec ExecSpec) (ExecResult, error) {
		sawErr = ctx.Err()
		return sr.run(ctx, spec)
	}
	tools, _ := build(t, demoAllowlist, Options{Runner: run})
	ctx, cancel := context.WithCancel(WithCaller(context.Background(), "http"))
	cancel()
	if _, err := tools["demo_deploy"].Run(ctx, json.RawMessage(`{"ENVV":"dev","dry_run":false}`)); err != nil {
		t.Fatal(err)
	}
	if sawErr != nil {
		t.Errorf("real mutation ran with a cancelled context: %v", sawErr)
	}
	// dry runs and reads keep following the caller
	if _, err := tools["demo_deploy"].Run(ctx, args("ENVV", "dev")); err != nil && sawErr == nil {
		t.Errorf("dry run should see the cancelled context")
	}
	if sawErr == nil {
		t.Errorf("dry run should see the cancelled context")
	}
}

func TestMutateDescriptionWarnsAboutShVars(t *testing.T) {
	tools, _ := build(t, demoAllowlist, Options{Runner: (&stubRunner{}).run})
	if d := tools["demo_deploy"].Description; !strings.Contains(d, "sh:") {
		t.Errorf("description: %q", d)
	}
}
