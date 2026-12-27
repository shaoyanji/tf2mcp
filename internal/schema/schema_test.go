package schema

import (
	"encoding/json"
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func ip(i int64) *int64 { return &i }

func testSchema(t *testing.T) *Schema {
	t.Helper()
	s, err := Compile([]Param{
		{Name: "HOST", Type: TypeEnum, Values: []string{"laptop", "server"}},
		{Name: "JOBS", Type: TypeInt, Min: ip(1), Max: ip(16), Optional: true},
		{Name: "VERBOSE", Type: TypeBool, Optional: true},
		{Name: "REF", Type: TypePattern, Pattern: "[a-z0-9._-]+", MaxLength: 64, Optional: true},
		{Name: "MESSAGE", Type: TypeString, Optional: true},
	}, map[string]bool{"MESSAGE": true})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func code(t *testing.T, err error) Code {
	t.Helper()
	d, ok := err.(*Denial)
	if !ok {
		t.Fatalf("want *Denial, got %T %v", err, err)
	}
	return d.Code
}

func TestValidHappyPath(t *testing.T) {
	s := testSchema(t)
	r, err := s.Validate(map[string]any{"HOST": "laptop", "JOBS": float64(4), "VERBOSE": true, "REF": "v1.2-rc"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Vars["JOBS"] != "4" || r.Vars["VERBOSE"] != "true" || r.Vars["HOST"] != "laptop" {
		t.Fatalf("bad vars %v", r.Vars)
	}
}

func TestUndeclaredAndSpecialArgsRejected(t *testing.T) {
	s := testSchema(t)
	for _, k := range []string{"dry_run", "force", "confirm", "CLI_ARGS", "ROOT_DIR", "PATH", "LD_PRELOAD", "TF2MCP_ARG_X", "extra"} {
		_, err := s.Validate(map[string]any{"HOST": "laptop", k: "x"})
		if code(t, err) != UndeclaredArg {
			t.Fatalf("%s accepted", k)
		}
	}
}

func TestMissingRequired(t *testing.T) {
	if code(t, func() error { _, e := testSchema(t).Validate(map[string]any{}); return e }()) != MissingArg {
		t.Fatal("expected MISSING_ARG")
	}
}

func TestInjectionPayloadsRejectedForEveryStringParam(t *testing.T) {
	payloads := []string{
		"; touch CANARY", "$(touch CANARY)", "`touch CANARY`", "a\nb", "a\x00b", "-rf", "--x",
		"../etc", "a/../b", "..", "{{env \"SECRET\"}}", "{{.X}}", "a b", "a;b", "a|b", "a&b",
		"a>b", "a<b", "'a'", "\"a\"", "a\\b", "a*b", "a?b", "a!b", "a#b", "a~b", "a(b)", "a{b}", "a[b]", "", "a\tb", "a\u2028b",
	}
	s := testSchema(t)
	for _, p := range payloads {
		for _, name := range []string{"HOST", "REF"} {
			args := map[string]any{"HOST": "laptop"}
			args[name] = p
			if _, err := s.Validate(args); err == nil {
				t.Errorf("%s accepted %q", name, p)
			}
		}
	}
}

func TestStrictJSONTypes(t *testing.T) {
	s := testSchema(t)
	cases := []map[string]any{
		{"HOST": "laptop", "JOBS": "4"},
		{"HOST": "laptop", "JOBS": 4.5},
		{"HOST": "laptop", "JOBS": float64(17)},
		{"HOST": "laptop", "JOBS": float64(0)},
		{"HOST": "laptop", "VERBOSE": "true"},
		{"HOST": "laptop", "VERBOSE": float64(1)},
		{"HOST": float64(1)},
		{"HOST": nil},
		{"HOST": []any{"laptop"}},
	}
	for i, c := range cases {
		if _, err := s.Validate(c); err == nil {
			t.Errorf("case %d accepted: %v", i, c)
		}
	}
}

func TestPatternMatchesWholeValue(t *testing.T) {
	s := testSchema(t)
	if _, err := s.Validate(map[string]any{"HOST": "laptop", "REF": "ok!"}); err == nil {
		t.Fatal("partial match accepted")
	}
	if _, err := s.Validate(map[string]any{"HOST": "laptop", "REF": strings.Repeat("a", 65)}); code(t, err) != TooLong {
		t.Fatal("max_length not enforced")
	}
}

func TestFreeStringDeliveredByEnvOnly(t *testing.T) {
	s := testSchema(t)
	msg := "fix: $(rm -rf /) `x` ; \"q\" 'q' \\ | & > <"
	r, err := s.Validate(map[string]any{"HOST": "laptop", "MESSAGE": msg})
	if err != nil {
		t.Fatal(err)
	}
	if r.Env["TF2MCP_ARG_MESSAGE"] != msg {
		t.Fatal("free string not byte-for-byte")
	}
	if _, ok := r.Vars["MESSAGE"]; ok {
		t.Fatal("free string leaked into Task vars")
	}
	for _, bad := range []string{"a{{b", "a\x00b", "a\nb", strings.Repeat("a", MaxFreeStringBytes+1)} {
		if _, err := s.Validate(map[string]any{"HOST": "laptop", "MESSAGE": bad}); err == nil {
			t.Errorf("free string accepted %q", bad[:min(len(bad), 10)])
		}
	}
}

func TestCompileRefusals(t *testing.T) {
	bad := map[string][]Param{
		"free without operator opt-in": {{Name: "M", Type: TypeString}},
		"pattern without max_length":   {{Name: "R", Type: TypePattern, Pattern: "[a-z]+"}},
		"bad regexp":                   {{Name: "R", Type: TypePattern, Pattern: "(", MaxLength: 5}},
		"enum value unsafe":            {{Name: "E", Type: TypeEnum, Values: []string{"a;b"}}},
		"enum empty":                   {{Name: "E", Type: TypeEnum}},
		"int no bounds":                {{Name: "I", Type: TypeInt}},
		"duplicate":                    {{Name: "B", Type: TypeBool}, {Name: "B", Type: TypeBool}},
		"bad name":                     {{Name: "a-b", Type: TypeBool}},
		"unknown type":                 {{Name: "X", Type: "weird"}},
	}
	for _, n := range []string{"CLI_ARGS", "CLI_ARGS_LIST", "CLI_FORCE", "ROOT_DIR", "TASKFILE_DIR", "TASK", "PATH", "HOME", "IFS", "BASH_ENV", "LD_PRELOAD", "DYLD_X", "TF2MCP_ARG_X", "USER_WORKING_DIR", "TASK_VERSION", "ALIAS"} {
		bad["shadow "+n] = []Param{{Name: n, Type: TypeBool}}
	}
	for name, ps := range bad {
		if _, err := Compile(ps, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestJSONSchemaShape(t *testing.T) {
	raw := testSchema(t).JSONSchema()
	b, _ := json.Marshal(raw)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m["additionalProperties"] != false || m["type"] != "object" {
		t.Fatalf("bad schema %s", b)
	}
	if req := m["required"].([]any); len(req) != 1 || req[0] != "HOST" {
		t.Fatalf("bad required %s", b)
	}
	props := m["properties"].(map[string]any)
	if _, ok := props["dry_run"]; ok {
		t.Fatal("dry_run present")
	}
}

// Fuzz: any accepted non-free value must stay one literal shell word when substituted.
func FuzzAcceptedValueIsInertShellWord(f *testing.F) {
	for _, s := range []string{"a", "a.b", "; x", "$(x)", "`x`", "a b", "-x", "a\nb"} {
		f.Add(s)
	}
	s, err := Compile([]Param{
		{Name: "REF", Type: TypePattern, Pattern: ".*", MaxLength: 64},
		{Name: "HOST", Type: TypeEnum, Values: []string{"laptop"}},
	}, nil)
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, v string) {
		r, err := s.Validate(map[string]any{"REF": v, "HOST": "laptop"})
		if err != nil {
			return
		}
		src := "echo " + r.Vars["REF"] + " " + r.Vars["HOST"]
		file, perr := syntax.NewParser().Parse(strings.NewReader(src), "")
		if perr != nil || len(file.Stmts) != 1 {
			t.Fatalf("structure changed for %q", v)
		}
		call, ok := file.Stmts[0].Cmd.(*syntax.CallExpr)
		if !ok || len(call.Args) != 3 || len(file.Stmts[0].Redirs) != 0 || file.Stmts[0].Background {
			t.Fatalf("structure changed for %q", v)
		}
		for _, w := range call.Args {
			for _, p := range w.Parts {
				if _, ok := p.(*syntax.Lit); !ok {
					t.Fatalf("non-literal word part for %q", v)
				}
			}
		}
		if call.Args[1].Lit() != v {
			t.Fatalf("value altered: %q vs %q", call.Args[1].Lit(), v)
		}
	})
}
