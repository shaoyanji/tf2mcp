# tf2mcp

tf2mcp serves an allowlisted subset of your [go-task](https://taskfile.dev) tasks as [MCP](https://modelcontextprotocol.io) tools. One binary, one `tf2mcp.toml`, standard library only.

Nothing is exposed by default. A task becomes a tool only if you list it in `tf2mcp.toml`, mark it `read` or `mutate`, and it passes the safety checks below.

## Why it is opt-in

A Taskfile is a shell script collection. Exposing every task to an agent would hand it every deploy, wipe and wake command you ever wrote. The allowlist is the whole trust decision: you name each task, and you say whether it only reads or can change things. Tasks that guard themselves with an agent-gate are refused even if listed.

## Quick start

```sh
go install github.com/shaoyanji/tf2mcp/cmd/tf2mcp@latest   # needs go-task (`task`) on PATH

cat > tf2mcp.toml <<'EOF'
[[task]]
name = "demo:status"
mode = "read"

[[task]]
name = "demo:deploy"
mode = "mutate"
EOF

tf2mcp check                         # validate the allowlist against the Taskfile
tf2mcp catalog --out TOOLS.md        # document the generated tools
tf2mcp serve --stdio                 # MCP over stdin/stdout (the default)
TF2MCP_TOKEN=... tf2mcp serve --http 127.0.0.1:8787   # Streamable HTTP, JSON mode
```

Commands (flags come from the standard `flag` package):

| Command | Flags | What it does |
|---|---|---|
| `serve` | `--config tf2mcp.toml`, `--dir D`, `--stdio`, `--http ADDR`, `--read-only` | Run the MCP server. `ADDR` may be a bare port (binds 127.0.0.1). `FLEET_READONLY=true` or `TF2MCP_READONLY=true` also set read-only. |
| `catalog` | `--config`, `--dir`, `--out TOOLS.md`, `--check` | Print or write a deterministic markdown catalog. `--check` exits 1 if the file is stale. |
| `check` | `--config`, `--dir` | Exit 1 if an allowlisted task cannot be exposed (unknown, gated, bad variables or patterns, name too long). Scanner warnings are printed and do not fail. |
| `--version` | | Print the version. |

Relative `dir` and `audit_log` paths in the allowlist are relative to the directory holding `tf2mcp.toml`. `taskfile` is relative to `dir`.

Transports:

- **stdio**: newline-delimited JSON-RPC, one response line per request, logs on stderr, exits on EOF. Batches are supported.
- **HTTP**: `POST /` with JSON-RPC (Streamable HTTP in JSON response mode only; `GET` returns 405, there are no sessions or SSE), `GET /healthz`. Auth is `Authorization: Bearer <TF2MCP_TOKEN>` only, compared in constant time. The default bind is 127.0.0.1; tf2mcp refuses to start on any other address without a token. Without a token, requests carrying a non-loopback `Origin` header are rejected (DNS rebinding). Bodies are capped at 1 MiB, with the same server timeouts as fleet-mcp (write timeout raised above the task timeout).
- Protocol: `initialize` negotiates 2024-11-05, 2025-03-26 or 2025-06-18 (default 2024-11-05) and advertises `tools`. Also `tools/list`, `tools/call`, `ping`. Unknown tool is `-32602`, unknown method `-32601`, bad JSON `-32700`. Notifications get no response. A tool call returns `content: [{type: "text", text: <json>}]`; validation errors, busy errors and failed tasks (non-zero exit) set `isError: true`.

## Allowlist reference

`tf2mcp.toml` is a small TOML subset: `[server]`, `[[task]]`, strings, integers, booleans, arrays of strings and `#` comments. Anything else, and any unknown key, is an error with a line number.

### `[server]` (optional)

| Key | Default | Meaning |
|---|---|---|
| `taskfile` | `Taskfile.yml` | Root Taskfile, relative to `dir`. |
| `dir` | `.` | Working directory for every `task` call. |
| `timeout` | `60s` | Per-call limit, a duration string (`"90s"`) or integer seconds. Maximum 10 minutes. |
| `max_output` | `65536` | Output cap in bytes (stdout and stderr combined). Maximum 16 MiB. |
| `pass_env` | `[]` | Extra environment variable names copied from the server's environment into task runs. |
| `audit_log` | none | File that receives one JSON line per call. |

### `[[task]]` (repeat per task)

| Key | Required | Meaning |
|---|---|---|
| `name` | yes | Exact go-task name, namespaces included (`infra:status`). Aliases do not count. |
| `mode` | yes | `read` or `mutate`. Mutate tools default to a dry run. |
| `tool` | no | Override for the derived tool name (`[A-Za-z0-9_-]`, 1 to 64 characters). |
| `description` | no | Extra text appended to the tool description. |
| `free_text` | no | Array of required variable names that may hold spaces and punctuation. `mutate` mode only: a free-text value can inject shell text into a command line that templates it, so the tool is never classified read-only (and is hidden under `--read-only`). |
| `var_pattern` | no | Array of `"VAR=regex"` strings. The regex must match the whole value and replaces the default charset for that variable. |

Duplicate tasks, bad modes and tool-name collisions are rejected when the file loads.

## How tools are derived

- **Discovery**: `task --list-all --json` gives names, descriptions, summaries and the file and line of each task. No yq or YAML library is needed: a small line scanner reads the one task block at that line to find `requires`, `task:` calls, `deps:` and the body text.
- **Name**: every character outside `[A-Za-z0-9_-]` becomes `_`, so `infra:status` is `infra_status`. More than 64 characters needs a `tool=` override.
- **Description**: the task's `desc`, then `summary`, then the allowlist `description`, then `Mode: read` or `Mode: mutate (dry_run defaults to true)`.
- **Input schema**: each variable in `requires.vars` becomes a required string property (with `maxLength`, and `enum` when the Taskfile declares one). Mutate tools add `dry_run` (boolean, default true). `additionalProperties` is false.
- **Result**: `{ok, task, mode, dry_run, exit_code, output, truncated, duration_ms}` as JSON text.

## Safety model

1. **Opt-in.** Only listed tasks exist. Unknown names, reserved variable names (`PATH`, `HOME`, `LD_*`, `TASK_*`, `AGENT_SESSION`, ...) and gated tasks are refused and reported, never silently exposed.
2. **Read and mutate.** Mutate tools run `task --dry <name>` unless the caller passes `dry_run: false`. The dry run prints the rendered commands and runs none of them (note: go-task still resolves global `sh:` variables). Tool descriptions say so. `--read-only` removes mutate tools entirely, so they are neither listed nor callable.
3. **No shell, no extra arguments.** The child is `task --taskfile F --dir D [--dry] NAME`, started directly with stdin from `/dev/null`. Inputs travel only through the child environment.
4. **Input validation, mandatory.** Passing values through the environment does not stop injection by itself. go-task expands `{{.NAME}}` textually into the command string before the shell runs it. This was verified: `NAME='x; echo PWNED'` produced `echo "hello x; echo PWNED"`, and a double quote in the value breaks out of the surrounding quoting. So tf2mcp validates every value before any process starts: the argument must be a string, non-empty, valid UTF-8, with no control characters or newlines, at most 256 bytes (4096 for `free_text`), and one of the declared `enum` values when there is one. Otherwise it must match `^[A-Za-z0-9._:/@=+,%-]+$`, must not start with `-` (it would read as an option) and must not contain a `..` path segment, unless `var_pattern` or `free_text` overrides that. Unknown and missing arguments are errors. Rejection messages never echo the value. `free_text` and `var_pattern` are your accepted risk: a pattern that allows `"`, `$`, backticks or `;` lets a caller inject into any task that uses the variable in a shell line. Because of that, `free_text` requires `mode = "mutate"` — a read tool that can inject isn't read — so it gets the dry-run default and disappears under `--read-only`.
5. **Timeouts and caps.** Each call has the server timeout; the child gets its own process group, which is killed when time runs out. A real (non-dry) mutation is detached from the caller's context, so a dropped HTTP connection or cancelled request does not kill it halfway; only the timeout does. The HTTP server's write timeout is raised above the task timeout so the response still arrives. Output is capped at `max_output`.
6. **Redaction.** Output, error text and audit entries pass through a redactor for bearer tokens, `token|secret|password|api_key = value` pairs, `ghp_`, `github_pat_`, `sk-` and `AGE-SECRET-KEY-` shapes. Output is redacted before the cap is applied (the runner captures a little extra for this), so a secret that straddles the cap leaves no prefix. It is best effort; do not allowlist tasks that print secrets. Replace it with `Options.Redact`.
7. **Audit.** One JSON line per call: time, tool, task, mode, dry_run, argument names with a short sha256 of each value (never the values; the hash is not a secret, so a low-entropy value such as an enum member can be recovered by guessing and re-hashing), exit code, duration and caller (`stdio` or `http`).
8. **Single-flight.** A second concurrent call to the same task returns a busy error, and only one real mutation runs at a time across all tools.
9. **Minimal child environment.** `PATH`, `HOME`, `LANG`, `TERM=dumb`, the names in `pass_env`, the validated variables, and two markers: `AGENT_SESSION=tf2mcp` and `TF2MCP=1`.
10. **Agent-gate refusal.** A task is refused when its body, any task it calls through `task:` or `deps:`, or any `scripts/*.sh` file it references mentions `agent-gate.sh` or `agent_gate`. Script detection is a text scan: any path ending in `.sh` named in a task body or script (`scripts/x.sh`, `./x.sh`, `tools/x.sh`) is read, up to a fixed depth. A script that exists but cannot be read refuses the task. A gate reached any other way (a script built from variables, a binary, a gate in a file the scan never names) is not found, and only the `AGENT_SESSION` marker stands behind it. Such a gate exists to stop agents, and tf2mcp has no terminal, so the gate would refuse it anyway; tf2mcp says so up front, in `check`, and in the server log. The `AGENT_SESSION` marker is defense in depth for gates that look at that variable. It is not a bypass and is not the reason for the refusal. The scanner fails closed: a task it cannot inspect is refused.

## Embedding as a library

```go
al, _ := tf2mcp.LoadAllowlist("tf2mcp.toml")
al.ResolvePaths(".") // relative dir and audit_log
opts := tf2mcp.Options{ReadOnly: false}
d, err := tf2mcp.Discover(ctx, al.Server, opts)
built, err := tf2mcp.Build(al, d, opts) // built.Tools, built.Refused, built.Warnings

m := &tf2mcp.MCP{Name: "my-server", Version: "1.0", Tools: built.Tools}
m.Tools = append(m.Tools, tf2mcp.Tool{ // hand-written tools sit next to generated ones
    Name: "hello", Description: "Say hello",
    InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
    Run: func(ctx context.Context, args json.RawMessage) (tf2mcp.Result, error) {
        return tf2mcp.Result{OK: true, Output: "hello"}, nil
    },
})
resp, _ := m.HandleMessage(ctx, requestBytes) // or m.Handle(ctx, method, params)
_ = m.ServeStdio(ctx, os.Stdin, os.Stdout)    // or m.Handler(token) for net/http
```

`Options` also takes `Runner` (replace process execution, used by tests), `TaskBin`, `Redact` and `Audit` (a callback per call).

## Limits

- Only variables in `requires.vars` become inputs. A task that reads other variables cannot be given them.
- Inputs arrive as environment variables. go-task's precedence is call vars, then task vars, then global vars, then environment, so if the Taskfile defines a variable with the same name, the Taskfile value wins and the input is ignored.
- `enum` given through `ref:`, YAML anchors and other unusual `requires` shapes are not understood. The variable is exposed without an enum and `check` prints a warning.
- Wildcard task names (`deploy:*`) cannot be allowlisted.
- `--dry` still evaluates global `sh:` variables, so a dry run is not completely side-effect free if your Taskfile has side effects there.
- Unix only (process groups).

## One file?

The request was a "one file MCP server". This is one binary configured by one `tf2mcp.toml`, in a small package of a few files (`allowlist.go`, `taskfile.go`, `tools.go`, `run.go`, `redact.go`, `server.go`) with a thin `cmd/tf2mcp/main.go`. It is not a single Go file, because the protocol handler needs to be importable so another server can serve generated tools next to its own. It has no dependencies. yq was not used: go-task is already required, `task --list-all --json` is authoritative for names, namespaces and locations, and a bounded line scanner covers the little else that is needed, without a second binary to install.

## Development

```sh
gofmt -l . && go vet ./... && go test -race ./...
PATH="$PWD/testdata/bin:$PATH" go run ./cmd/tf2mcp catalog --config testdata/fixture/tf2mcp.toml --out TOOLS.md
```

Tests use a stub `task` (`testdata/bin/task`) and need no network. One integration test runs the real go-task and is skipped when `task` is not on PATH. `TOOLS.md` is generated from the fixture and checked in CI.
