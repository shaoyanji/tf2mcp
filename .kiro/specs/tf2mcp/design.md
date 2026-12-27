# Design
See the architecture in the brief: Tool/Admin/Approval surfaces -> Registry (atomic snapshot)
-> Policy gate -> Worker (re-exec `tf2mcp __worker`) -> Audit.
Key decisions:
- Pure packages (policy, analysis, schema, lint) take parsed model values and return decisions with stable codes.
- Inspection and execution both run in the worker; inspection uses go-task paths verified not to evaluate sh:/dotenv.
- Registry: atomic.Pointer[Snapshot]; Acquire(tool) takes a per-generation mutex-protected refcount and fails with REVOKED once the generation is closed.
- Consistency: pinned (digest + fingerprint check) or snapshot (content-addressed copy / nix store).
- Plans: in-memory map with CAS state transitions.
