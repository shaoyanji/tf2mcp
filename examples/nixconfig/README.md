# Starter allowlist for nixconfig

`tf2mcp.toml` in this directory exposes nine read-only tasks of the nixconfig repository as MCP tools. It is an example, not a default: nothing is exposed until you run `tf2mcp serve` with it.

```sh
tf2mcp check --config examples/nixconfig/tf2mcp.toml --dir /path/to/nixconfig
tf2mcp serve --config examples/nixconfig/tf2mcp.toml --dir /path/to/nixconfig --stdio
```

`--dir` overrides `server.dir`. Without it, `dir = "."` is relative to the directory holding the toml, so copy the file to the nixconfig repository root to drop the flag.

## What was verified

Every task below exists and is ungated on both of these trees:

- the `upgrade-resilience` working tree at `/projects/sandbox/nixconfig` (read only, nothing was written there), and
- `git archive a2a-workers`, the branch that has `scripts/task/lib/agent-gate.sh` and the gate calls (extracted under a scratch directory and deleted afterwards).

`tf2mcp check` printed `9 tools, no problems` and exited 0 for both. The task files and scripts cited below are byte-identical on the two branches (`git diff upgrade-resilience a2a-workers` over `Taskfile.yml`, `taskfiles/ops.yml`, `taskfiles/apps.yml` and the four scripts is empty), and the task line numbers are the same on both. `taskfiles/agents.yml` differs only after line 622, past the two tasks used here. `grep agent-gate` finds nothing in any cited script or in `Taskfile.yml`, `taskfiles/ops.yml`, `taskfiles/apps.yml` and `taskfiles/agents.yml` on `a2a-workers`.

Dry runs (`task --dry`, nothing executed) of all nine in the working tree rendered exactly the commands in the table. `git status` of the nixconfig checkout was clean afterwards.

## Per-task evidence

Line numbers are in the working tree (and equal on `a2a-workers`).

| Task | Defined at | Commands read | Scripts read | Why it is read-only |
|---|---|---|---|---|
| `status` | `Taskfile.yml:345` | `:348` `git status --short`, `:349` `echo "host=$(hostname)"` | none | Prints repository state and the host name. `git status` may refresh the index stat cache but changes no content. |
| `menu:list` | `Taskfile.yml:370` | `:373` `bash scripts/task/menu.sh --list` | `scripts/task/menu.sh:24-60,124-127` | The `--list` mode runs `task --list-all --json` and `jq`, then exits before any `gum` code (`:132`). |
| `menu:json` | `Taskfile.yml:366` | `:369` `bash scripts/task/menu.sh --json` | `scripts/task/menu.sh:51,117-121` | Same path, JSON output. No redirections, no writes. |
| `apps:vendors` | `taskfiles/apps.yml:28` | `:40-47` one `printf` with five public careers URLs | none | Pure `printf`. The desc says "read-only, adds no rows". |
| `agents:xs:queue` | `taskfiles/agents.yml:564` | `:574` `bash scripts/task/xs-turn-queue.sh` | `scripts/task/xs-turn-queue.sh:11-50` | Counts lines of two state files with `grep -c` and `jq`, prints the state path, counts, the oldest timestamp, one subject and the last rejected `{subject, outcome, ts}`. No body text, no network. |
| `agents:ledger:list` | `taskfiles/agents.yml:424` | `:436` `bash scripts/task/issue-ledger.sh list` | `scripts/task/issue-ledger.sh:87-100` (only `list` runs; `record` at `:45-85` is the writer and is not reachable from this task) | Reads `~/.local/state/nixconfig/issue-ledger.jsonl` with `jq`/`tail`. `CLASS` and `LIMIT` have defaults in the task `env:` (`:432-434`), so there is no required input. The ledger holds free-text subject, outcome and fix fields: the redactor applies, but treat the output as local operator notes. |
| `ops:docs:budget` | `taskfiles/ops.yml:837` | `:848` `bash scripts/task/docs-budget.sh` | `scripts/task/docs-budget.sh:12-93` | Counts lines with `wc -l` and `git ls-files`. Prints `ok`/`OVER` lines. The only `exit` is the status code. |
| `ops:sentinel:status` | `taskfiles/ops.yml:76` | `:83-85` `systemctl status ... --no-pager`, `systemctl list-timers`, `jq -c` on `status.json` | none | `status` and `list-timers` are read verbs, each with `\|\| true`. The `start` verb lives in `ops:sentinel:run` (`:66-74`), which is not allowlisted. Reads a local file only. |
| `ops:ledger` | `taskfiles/ops.yml:87` | `:98-99` `tail -n {{.N \| default 50}} /var/lib/fleet-sentinel/ledger.jsonl \| jq -c '{...}'` | none | Reads a local ledger of sentinel observations (ts, state, reasons, counters). `requires: vars: [N]` (`:94-95`; the command is `:98-99`) is the only input. `N` is expanded into the shell line by go-task, so the toml pins it with `var_pattern = ["N=^[0-9]{1,4}$"]`. |

### Considered and left out

| Task | Reason |
|---|---|
| `help` (`Taskfile.yml:223`) | Calls `scripts/task/taskfile-list.sh`, which writes a cache file under `~/.cache/nixconfig` (`taskfile-list.sh:55-67`). |
| `check:list`, `check:verify` (`taskfiles/check.yml:18,30`) | `scripts/task/check.sh:36` runs `nix eval`; heavy and needs a flake evaluation. |
| `ops:kg:*`, `checks:nix:comments`, `checks:cv:evidence`, `checks:images` | Run `nix eval` or read external state. |
| `agents:ci:preflight` (`taskfiles/agents.yml:1325`) | Runs `taskfile-graph.sh`, which writes temp files, calls `nix`, and refreshes the cache (`taskfile-graph.sh:42,124`). |
| `apps:git:status` (`taskfiles/apps.yml:360`) | `scripts/task/apps-typst.sh:1-12` delegates to another host over ssh when the mount is absent. |
| `agents:fleetpane` (`taskfiles/agents.yml:622`) | Opens one ssh per host. |
| `ops:health` (`taskfiles/ops.yml:11`) | Runs `hm-unit-gate` live mode, which was not read. |
| `ops:sentinel:run`, `infra:*` | Start units or mutate hosts. |

## Runtime requirements and caveats

- Every task invocation, including `--dry`, expands the global `SECRETS` var from `Taskfile.yml:29`: `bash -c 'r=$(git -C . rev-parse --show-toplevel ...); bash "$r/scripts/task/lib/paths.sh" secrets-dir'`. It prints a directory name (`scripts/task/lib/paths.sh:52-60`, no secret content). It needs `dir` to be a git checkout, or `$HOME/Documents/nixconfig`. A plain `git archive` extract fails every task run with `exit status 127` (listing and `tf2mcp check` still work, since they use `task --list-all`). tf2mcp's child environment has only `PATH`, `HOME`, `LANG` and `TERM`.
- Tool commands need `git`, `jq`, `bash`, and for the sentinel tasks `systemctl`, on `PATH`.
- `ops:sentinel:status`, `ops:ledger` and `agents:xs:queue` read machine-local state, so results depend on the host running `tf2mcp`.
- The working tree `upgrade-resilience` has no gate script, so there `infra:wol:eisen` is not refused (it is `mutate` and would pass `check`). The refusal below is what a gated branch such as `a2a-workers` shows.

## Gated task refusal

A copy of the toml with this appended, checked against the `a2a-workers` extract:

```toml
[[task]]
name = "infra:wol:eisen"
mode = "mutate"
```

```
$ tf2mcp check --config gated.toml --dir <a2a-workers extract>
ok       status -> status (read)
...
ok       ops:ledger -> ops_ledger (read)
REFUSED  infra:wol:eisen: task infra:wol:eisen (<extract>/taskfiles/infra.yml:813) mentions agent-gate; fleet-mcp-style callers have no terminal, so the gate would refuse them anyway
tf2mcp check: 1 allowlisted task(s) cannot be exposed
exit 1
```

The task's first command is `bash scripts/task/lib/agent-gate.sh infra:wol:eisen "task infra:wol:eisen"` (`taskfiles/infra.yml:826` on `a2a-workers`; the task is defined at `:813` there and `:811` in the working tree). Other gated tasks on that branch: `burgernas:wol` (`taskfiles/burgernas.yml:49`), `burgernas:poweroff` (`:67`), `infra:apply:fleet` (`infra.yml:801`), `dev:qmd:sync:eisen` (`dev.yml:420`).

## The allowlist

```toml
# Starter allowlist for the nixconfig repository: read-only tasks only.
#
# Use it from a checkout:
#   tf2mcp check --config examples/nixconfig/tf2mcp.toml --dir /path/to/nixconfig
#   tf2mcp serve --config examples/nixconfig/tf2mcp.toml --dir /path/to/nixconfig --stdio
# or copy this file to the repository root, where dir = "." is correct.
# Evidence for every entry is in README.md next to this file.

[server]
taskfile = "Taskfile.yml"
dir = "."
timeout = "60s"
max_output = 65536
# audit_log is left unset: the setting is a plain path and "~" is not expanded.
# Set an absolute path, for example audit_log = "/home/you/.local/state/tf2mcp/audit.jsonl".

[[task]]
name = "status"
mode = "read"

[[task]]
name = "menu:list"
mode = "read"

[[task]]
name = "menu:json"
mode = "read"

[[task]]
name = "apps:vendors"
mode = "read"

[[task]]
name = "agents:xs:queue"
mode = "read"

[[task]]
name = "agents:ledger:list"
mode = "read"

[[task]]
name = "ops:docs:budget"
mode = "read"

[[task]]
name = "ops:sentinel:status"
mode = "read"

# The only task with an input. N is a line count; accept 1 to 4 digits only.
[[task]]
name = "ops:ledger"
mode = "read"
var_pattern = ["N=^[0-9]{1,4}$"]

# Example of a task `check` refuses. Its body calls scripts/task/lib/agent-gate.sh
# (branch a2a-workers), which fails closed for callers without a terminal, so
# `tf2mcp check` exits 1 with "mentions agent-gate; fleet-mcp-style callers have
# no terminal, so the gate would refuse them anyway". Leave it commented out.
#
# [[task]]
# name = "infra:wol:eisen"
# mode = "mutate"
```
