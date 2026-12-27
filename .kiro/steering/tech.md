# Tech
- Go (current stable), Linux + macOS, one static binary. No database; state is files
  under $XDG_STATE_HOME/tf2mcp (0600 files, 0700 dirs, atomic rename).
- MCP: github.com/modelcontextprotocol/go-sdk. Parsing/execution: github.com/go-task/task/v3
  (exact pin, only imported by internal/taskengine, enforced by an import-boundary test).
- Shell analysis: mvdan.cc/sh/v3/syntax. Templates: text/template/parse. CLI: cobra.
- All go-task use happens in a child: `tf2mcp __worker` (empty env, JSON on stdin, results
  on fd 3, own process group, SIGTERM then SIGKILL after 5s).
- Strict YAML decode for everything tf2mcp owns. Read pinned library source before coding
  against it. Deviations go in docs/decisions.md.
- Tests: adversarial test first, `-race`, canary files, e2e against the built binary.
- policy, analysis, schema, lint do no I/O. Every denial has a stable code.
