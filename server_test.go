package tf2mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testMCP(t *testing.T, opts Options) (*MCP, *stubRunner) {
	t.Helper()
	sr := &stubRunner{}
	opts.Runner = sr.run
	_, b := build(t, demoAllowlist, opts)
	return &MCP{Version: "test", Tools: b.Tools}, sr
}

// rpc sends one message and decodes the response (nil when none).
func rpc(t *testing.T, m *MCP, msg string) map[string]any {
	t.Helper()
	resp, _ := m.HandleMessage(context.Background(), []byte(msg))
	if resp == nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(resp, &out); err != nil {
		t.Fatalf("response %q: %v", resp, err)
	}
	return out
}

func errCode(r map[string]any) float64 {
	e, _ := r["error"].(map[string]any)
	c, _ := e["code"].(float64)
	return c
}

func TestInitializeNegotiation(t *testing.T) {
	m, _ := testMCP(t, Options{})
	for in, want := range map[string]string{
		"2024-11-05": "2024-11-05", "2025-03-26": "2025-03-26", "2025-06-18": "2025-06-18",
		"2099-01-01": "2024-11-05", "": "2024-11-05",
	} {
		r := rpc(t, m, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+in+`"}}`)
		res := r["result"].(map[string]any)
		if res["protocolVersion"] != want {
			t.Errorf("%q negotiated %v, want %s", in, res["protocolVersion"], want)
		}
		if caps := res["capabilities"].(map[string]any); caps["tools"] == nil {
			t.Errorf("capabilities = %v", caps)
		}
		si := res["serverInfo"].(map[string]any)
		if si["name"] != "tf2mcp" || si["version"] != "test" {
			t.Errorf("serverInfo = %v", si)
		}
	}
}

func TestMethods(t *testing.T) {
	m, sr := testMCP(t, Options{})
	for _, tc := range []struct {
		name, msg string
		code      float64 // expected error code, 0 for success
		check     func(t *testing.T, r map[string]any)
	}{
		{"ping", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, 0, nil},
		{"resources", `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, 0, nil},
		{"prompts", `{"jsonrpc":"2.0","id":1,"method":"prompts/list"}`, 0, nil},
		{"setLevel", `{"jsonrpc":"2.0","id":1,"method":"logging/setLevel"}`, 0, nil},
		{"unknown method", `{"jsonrpc":"2.0","id":1,"method":"nope"}`, -32601, nil},
		{"unknown tool", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`, -32602, nil},
		{"bad params", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":"x"}`, -32602, nil},
		{"no method", `{"jsonrpc":"2.0","id":1}`, -32600, nil},
		{"string id", `{"jsonrpc":"2.0","id":"abc","method":"ping"}`, 0, func(t *testing.T, r map[string]any) {
			if r["id"] != "abc" {
				t.Errorf("id = %v", r["id"])
			}
		}},
		{"list", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 0, func(t *testing.T, r map[string]any) {
			tools := r["result"].(map[string]any)["tools"].([]any)
			if len(tools) != 5 {
				t.Fatalf("%d tools", len(tools))
			}
			first := tools[0].(map[string]any)
			if first["name"] != "demo_status" || first["inputSchema"] == nil || first["description"] == "" {
				t.Errorf("first = %v", first)
			}
		}},
		{"call read", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"demo_status"}}`, 0, func(t *testing.T, r map[string]any) {
			res := r["result"].(map[string]any)
			if res["isError"] != nil {
				t.Errorf("isError set: %v", res)
			}
			c := res["content"].([]any)[0].(map[string]any)
			var got Result
			if err := json.Unmarshal([]byte(c["text"].(string)), &got); err != nil || c["type"] != "text" || !got.OK || got.Task != "demo:status" {
				t.Errorf("content = %v (%v)", c, err)
			}
		}},
		{"call null args", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"demo_status","arguments":null}}`, 0, nil},
		{"validation error is isError", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"demo_echo","arguments":{"NAME":"x; id"}}}`, 0, func(t *testing.T, r map[string]any) {
			res := r["result"].(map[string]any)
			if res["isError"] != true || !strings.Contains(res["content"].([]any)[0].(map[string]any)["text"].(string), "may only contain") {
				t.Errorf("res = %v", res)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rpc(t, m, tc.msg)
			if got := errCode(r); got != tc.code {
				t.Fatalf("code = %v, want %v (%v)", got, tc.code, r)
			}
			if tc.code == 0 && r["result"] == nil {
				t.Fatalf("no result: %v", r)
			}
			if tc.check != nil {
				tc.check(t, r)
			}
		})
	}
	if sr.count() != 2 { // the two successful calls; the injection never ran
		t.Errorf("runner calls = %d, want 2", sr.count())
	}
}

func TestFailedTaskIsErrorResult(t *testing.T) {
	sr := &stubRunner{fn: func(ExecSpec) (ExecResult, error) { return ExecResult{Output: "boom\n", ExitCode: 3}, nil }}
	_, b := build(t, demoAllowlist, Options{Runner: sr.run})
	m := &MCP{Tools: b.Tools}
	r := rpc(t, m, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"demo_status"}}`)
	res := r["result"].(map[string]any)
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if res["isError"] != true || !strings.Contains(text, `"exit_code":3`) {
		t.Errorf("res = %v", res)
	}
}

func TestNotificationsGetNoResponse(t *testing.T) {
	m, _ := testMCP(t, Options{})
	for _, msg := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"ping"}`, // no id: a notification, even for a known method
		`{"jsonrpc":"2.0","id":9,"method":"notifications/cancelled"}`,
		`{"jsonrpc":"2.0","method":"unknown/thing"}`,
	} {
		if resp, ok := m.HandleMessage(context.Background(), []byte(msg)); resp != nil || !ok {
			t.Errorf("%s -> %q ok=%v", msg, resp, ok)
		}
	}
}

func TestParseErrorAndBatch(t *testing.T) {
	m, _ := testMCP(t, Options{})
	resp, ok := m.HandleMessage(context.Background(), []byte(`{not json`))
	if ok || !strings.Contains(string(resp), "-32700") {
		t.Errorf("parse error: %q ok=%v", resp, ok)
	}
	resp, _ = m.HandleMessage(context.Background(), []byte(`[]`))
	if !strings.Contains(string(resp), "-32600") {
		t.Errorf("empty batch: %q", resp)
	}
	resp, _ = m.HandleMessage(context.Background(), []byte(`[
		{"jsonrpc":"2.0","id":1,"method":"ping"},
		{"jsonrpc":"2.0","method":"notifications/initialized"},
		{"jsonrpc":"2.0","id":2,"method":"nope"},
		7]`))
	var out []map[string]any
	if err := json.Unmarshal(resp, &out); err != nil || len(out) != 3 {
		t.Fatalf("batch = %q (%v)", resp, err)
	}
	if out[0]["id"] != float64(1) || errCode(out[1]) != -32601 || errCode(out[2]) != -32600 {
		t.Errorf("batch = %v", out)
	}
	if resp, ok := m.HandleMessage(context.Background(), []byte(`[{"jsonrpc":"2.0","method":"notifications/initialized"}]`)); resp != nil || !ok {
		t.Errorf("notification-only batch -> %q", resp)
	}
}

func TestReadOnlyServerHidesMutators(t *testing.T) {
	m, _ := testMCP(t, Options{ReadOnly: true})
	r := rpc(t, m, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	for _, tl := range r["result"].(map[string]any)["tools"].([]any) {
		if tl.(map[string]any)["name"] == "demo_deploy" {
			t.Error("mutate tool listed in read-only mode")
		}
	}
	r = rpc(t, m, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"demo_deploy","arguments":{"ENVV":"dev"}}}`)
	if errCode(r) != -32602 {
		t.Errorf("call = %v", r)
	}
}

func TestServeStdio(t *testing.T) {
	m, _ := testMCP(t, Options{})
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`garbage` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`) // no trailing newline
	var out bytes.Buffer
	if err := m.ServeStdio(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "-32700") || !strings.Contains(lines[2], `"id":2`) {
		t.Errorf("lines = %q", lines)
	}
}

func TestServeStdioTooLong(t *testing.T) {
	m, _ := testMCP(t, Options{})
	var out bytes.Buffer
	err := m.ServeStdio(context.Background(), strings.NewReader(strings.Repeat("x", maxLine+10)+"\n"), &out)
	if err == nil || !strings.Contains(out.String(), "exceeds 1 MiB") {
		t.Errorf("err=%v out=%q", err, out.String())
	}
}

func TestHTTP(t *testing.T) {
	m, _ := testMCP(t, Options{})
	srv := httptest.NewServer(m.Handler("s3cret"))
	defer srv.Close()
	do := func(method, path, auth, body string, hdr ...string) (int, string, http.Header) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if code, body, h := do("POST", "/", "", ping); code != 401 || !strings.Contains(body, "-32001") || h.Get("WWW-Authenticate") == "" {
		t.Errorf("no token: %d %s", code, body)
	}
	for _, bad := range []string{"Bearer wrong", "Basic s3cret", "s3cret", "Bearer "} {
		if code, _, _ := do("POST", "/", bad, ping); code != 401 {
			t.Errorf("%q -> %d", bad, code)
		}
	}
	if code, body, _ := do("POST", "/?token=s3cret", "", ping); code != 401 {
		t.Errorf("query token accepted: %d %s", code, body)
	}
	if code, body, h := do("POST", "/", "Bearer s3cret", ping); code != 200 || !strings.Contains(body, `"result"`) || h.Get("content-type") != "application/json" {
		t.Errorf("auth ok: %d %s", code, body)
	}
	if code, _, h := do("GET", "/", "Bearer s3cret", ""); code != 405 || h.Get("Allow") != "POST" {
		t.Errorf("GET = %d", code)
	}
	if code, _, _ := do("DELETE", "/", "Bearer s3cret", ""); code != 405 {
		t.Errorf("DELETE = %d", code)
	}
	if code, _, _ := do("POST", "/", "Bearer s3cret", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != 202 {
		t.Errorf("notification = %d", code)
	}
	if code, body, _ := do("POST", "/", "Bearer s3cret", `{bad`); code != 400 || !strings.Contains(body, "-32700") {
		t.Errorf("parse error = %d %s", code, body)
	}
	if code, _, _ := do("POST", "/", "Bearer s3cret", strings.Repeat("x", maxLine+1)); code != 413 {
		t.Errorf("oversize = %d", code)
	}
	if code, body, _ := do("GET", "/healthz", "", ""); code != 200 || !strings.Contains(body, `"tools":5`) || strings.Contains(body, "demo_") {
		t.Errorf("healthz = %d %s", code, body)
	}
	if code, _, _ := do("POST", "/other", "Bearer s3cret", ping); code != 404 {
		t.Errorf("/other = %d", code)
	}
}

func TestHTTPNoTokenRejectsForeignOrigin(t *testing.T) {
	m, _ := testMCP(t, Options{})
	srv := httptest.NewServer(m.Handler(""))
	defer srv.Close()
	post := func(origin string) int {
		req, _ := http.NewRequest("POST", srv.URL+"/", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := post(""); c != 200 {
		t.Errorf("no origin = %d", c)
	}
	if c := post("http://localhost:3000"); c != 200 {
		t.Errorf("localhost origin = %d", c)
	}
	if c := post("https://evil.example"); c != 403 {
		t.Errorf("foreign origin = %d", c)
	}
}

func TestCheckListenAddr(t *testing.T) {
	for addr, token := range map[string]string{
		"127.0.0.1:8787": "", "[::1]:8787": "", "localhost:1": "", "0.0.0.0:8787": "t", ":8787": "t", "10.0.0.5:1": "t",
	} {
		if err := CheckListenAddr(addr, token); err != nil {
			t.Errorf("%s with token %q: %v", addr, token, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:8787", ":8787", "10.0.0.5:1", "example.com:80"} {
		if err := CheckListenAddr(addr, ""); err == nil || !strings.Contains(err.Error(), "TF2MCP_TOKEN") {
			t.Errorf("%s without token: %v", addr, err)
		}
	}
	if err := CheckListenAddr("8787", ""); err == nil {
		t.Error("bare port accepted by the library")
	}
}

func TestCatalogDeterministic(t *testing.T) {
	_, b := build(t, demoAllowlist, Options{})
	a, c := Catalog(b.Tools), Catalog(b.Tools)
	if a != c {
		t.Fatal("not deterministic")
	}
	for _, want := range []string{"## demo_deploy", "- Task: `demo:deploy`", "- Mode: mutate", "| `ENVV` | string | yes | one of dev, prod", "| `dry_run` | boolean | no | default true", "No inputs."} {
		if !strings.Contains(a, want) {
			t.Errorf("catalog lacks %q", want)
		}
	}
}
