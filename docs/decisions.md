# Decisions
- D1: Two conflicting briefs were received (first truncated at §12, second truncated in §11 Risk 3). The second, which states it is the full brief, governs.
- D2: Module path github.com/shaoyanji/tf2mcp. Pins resolved at M0 from the module proxy (see go.mod).

## D3: Reconciling the late-arriving sections 8-12 (generic MCP-server text)
The third paste (credentials, transports, lint D1-A3, test plan 10.x, milestones M1-M6, non-goals) describes
a different server shape than the tf2mcp brief (no Taskfiles, upstream secrets, idempotency keys, rate limits).
Its section 13 says earlier sections win on conflict. Applied as follows.

Earlier brief wins (tf2mcp text governs):
- Credentials: tool / admin / approver (not read/write client tokens, no scopes, no `token issue`).
- Lint: rules TF001-TF204 and the 100-point per-task scoring (not D1-A3, not the 5-category score).
- Approval: plans via `tf2mcp approve <id>` on the approval API; ports 7410 (tool) and 7411 (admin/approvals).
- Test risk numbering: the tf2mcp list (1 injection, 2 reload, 3 reachability, 4 dry-run, 5 generations).
  The 10.2-10.6 labels (injected content, credential exposure, local port, escalation, runaway) are NOT used as risk
  numbers; their test ideas are kept as extra test groups named E-INJ, E-CRED, E-PORT, E-ESC, E-RUN.
- Not applicable to tf2mcp, not built: upstream secrets, idempotency keys, rate-limit retry delay,
  optimistic-conflict errors, per-client audit scoping, 5c crash-atomicity of a "write" (tasks are arbitrary processes).

Adopted because additive and at least as strict:
- Tokens: 32 random bytes with a recognisable prefix; header-only (`Authorization: Bearer`); constant-time compare;
  a token seen in a query string is rejected; Host must be 127.0.0.1:<port> or localhost:<port>; Origin allowlist empty by default;
  no CORS headers; 1 MiB request body cap enforced while reading; port in use is a startup error; no other listeners.
- Stdio: stdout carries only protocol messages; no port opened; stdin close ends the run and kills the worker group.
- Redact tokens/secrets before a log line is written. Mcp-Session-Id is never identity.
- Release gate: no skipped/quarantined/retried adversarial tests; each security fix has a regression test that failed first.
- Non-goals: remote access, multi-user, defence against same-UID malware, detecting all prompt injection,
  model approval, GUI, plugins, telemetry. (Brief 2 allows non-loopback with TLS; the non-goal wins: loopback only.)
- Tool results from tasks are untrusted: ANSI/control/zero-width/bidi characters in output are escaped and the result flagged.

Open (needs the operator's answer, nothing built on them yet):
- Q1: Earlier brief stores the three credentials in 0600 files; the added token rules say hash-only, shown once.
  Hash-only is stricter, so it is the plan unless told otherwise (the server needs only hashes; the CLI approver
  credential would be a hash-checked secret typed or file-supplied by the operator).
- Q2: A query-string token: "revoke" means rotate the single tool credential. Confirm that outage is acceptable.
- Q3: Section 11 test list for risks 3-5 in the tf2mcp brief was cut off; reachability, dry-run and generation tests
  are derived from sections 3-8 and the requirements file instead.

## D4: Sections 10-11 received (supersede the M1-M6 adaptation in D3)
- Milestones and the five risk suites now follow the brief's numbering and the "From" milestone for each test.
  Execution is plan-only until M5; M1-M4 must not start a task process (checked by a child-process counter in tests).
- Suites assert observed state (markers, argv, process counts, tools/list, digests, audit); each exploit fixture has a control
  that runs it with plain `task` and fails the test if no damage occurs; scripted always-hostile client; clean state per test.
- Conflict, unresolved: tests/milestones reference `read`/`write` client tokens (2h, M4, M5), `token issue`, and the section 9 lint
  rules/score (example scoring 69), which D3 had replaced with tool/admin/approver credentials and TF001-TF204. These only bite at
  M3 (lint) and M4 (credentials). M1 and M2 do not depend on them. Needs a decision before M3.
- Test 3c requires alias and include-namespace resolution before filtering, and 3g requires the opaque-script operator acceptance.
  Both are in M1 scope; earlier text said opaque tasks are only labeled, so "not generated without explicit operator acceptance" is adopted (stricter).
