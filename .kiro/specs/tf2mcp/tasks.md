# Tasks (milestones adapted from the pasted M1-M6; each starts when the previous meets its criteria)
- [x] M0 scaffold, steering, specs, threat model, decisions
- [x] schema package (param types, arg validation, fuzz)  [risk 1]
- [ ] M1 Core, no network: sidecar + config strict decode, closure/digest, analysis (reachability, shell/template),
      policy, generation registry (acquire/revoke), plans, audit log (one entry per state change, fail closed)
- [ ] M2 Worker + stdio: taskengine, `__worker` (empty env, fd3, process groups), `serve --stdio` read-only tools;
      stdout only protocol; no port; output escaping/caps/redaction
- [ ] M3 Lint: TF001-TF204 each with passing and failing fixture; byte-identical JSON on rerun; CI blocks merge
- [ ] M4 HTTP + credentials: tool/admin/approval listeners, Host/Origin/body-cap/header-only token tests, revoke on next request
- [ ] M5 Mutating and destructive tools with plans and CLI approval (args-hash bound, single use, shows exact args)
- [ ] M6 Release: gate (no skipped adversarial tests), README quickstart, upgrade/rollback test on populated state
Cut order if scope shrinks: M5 first (ship read-only), never weaken approval.
