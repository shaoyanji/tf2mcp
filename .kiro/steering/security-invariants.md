# Security invariants
1. Inspection never executes anything from a Taskfile (no sh: vars, status, preconditions, dotenv sh evaluation).
2. Every argument is validated against a declared typed param before any worker starts; undeclared args are rejected.
3. Strings containing `{{`, NUL or newlines are always rejected. Free strings travel only as TF2MCP_ARG_<NAME> env vars.
4. Repo content (Taskfile, sidecar) is a claim, never a grant. Operator policy decides; the stricter value wins.
5. Every new definition digest needs operator approval, including apparently read-only mounts.
6. Executed definitions equal approved definitions: digest verified before setup, parsed-Taskfile fingerprint verified before commands; mismatch => STALE_GENERATION, never fall through.
7. Deny is transitive over everything reachable; unresolvable task references block exposure.
8. Destructive tasks always need an approved plan. No tool has dry_run/force/confirm. Approval is never an MCP tool; the model cannot approve.
9. Plans: 128-bit id, 10 min TTL, single use, consumed atomically, bound to session/task/args/generation/policy hash, memory only.
10. Unmount: once it returns, no new call or plan starts. Credentials (tool/admin/approver) are separate, constant-time compared, never logged or passed as CLI args.
11. Failure in validation, policy, state or audit fails closed (audit failure refuses mutating/destructive calls).
12. Never claim more than is verified: opaque shell-outs are labeled; tf2mcp is not a sandbox.
