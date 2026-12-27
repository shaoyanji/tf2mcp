# Tasks: milestones from the brief (sections 10-11). Order is fixed. M1-M4 never start a task process.
Done: scaffold/steering/specs/threat model; internal/schema (typed params, validation, fuzz).

- [ ] M1 Mount and generate: mount/unmount on state dir; Taskfile parse with includes (no execution);
      tools + input schemas; allow/deny with reachability; per-generation digest; mount report with exclusion reasons and paths.
      Tests: 3a-3e, 3g, 4a (+ same digest twice, include/dotenv change changes digest, unparseable => no mount, unmount leaves repo untouched)
- [ ] M2 Plan-only stdio: serve --stdio, tools/list, tools/call returns a labeled plan (commands, dep order, unresolved sh: vars);
      two mounts with same task name do not collide; stdout protocol only; no port. Tests: 4b, 4d
- [ ] M3 Lint: lint / lint --json, section 9 rules and scoring on the generated tools (same tools serve exposes); example scores 69;
      byte-identical JSON; exit codes + --min-score. Test: 4c
- [ ] M4 HTTP + admin + digest approval: streamable HTTP, tokens, mount/unmount on running server, watcher => pending generations,
      approval by exact digest with diff, atomic swap; admin ops never registered as tools. Tests: 2a, 2c-2h, 5f, 5g, all of 8.2/8.3
- [ ] M5 Execution: worker, pinned generation, restricted env, limits/timeouts/process-tree kill, held approval. Mounts stay plan-only until
      operator enables execution. Tests: 1a-1g, 2b, 3f, 4e, 4f, 5a-5e (barrier-based), controls that prove each exploit works with plain task
- [ ] M6 Release: gate in 10.7, README quickstart stating limits (3g opaque scripts, 5d unpinned files), upgrade/rollback, agent-eval baseline
Cut rule: if scope shrinks, cut M5; then the replacement check is "every tool x every payload starts zero child processes".
