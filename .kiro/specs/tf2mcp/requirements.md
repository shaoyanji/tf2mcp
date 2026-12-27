# Requirements (EARS). Tags: R1 injection, R2 reload escalation, R3 reachability, R4 dry-run, R5 generations.
## Arguments
- R1-1: WHEN a call carries an argument not declared in the tool schema, the system SHALL reject it with UNDECLARED_ARG before starting a worker.
- R1-2: WHEN a string value contains NUL, a newline, `{{`, a leading `-`, a `..` path segment, or a char outside [A-Za-z0-9_@%+=:,./-], the system SHALL reject it unless the param is an approved free string.
- R1-3: WHEN a pattern param has no max_length, the system SHALL refuse the task at mount time.
- R1-4: The system SHALL deliver free strings only as env TF2MCP_ARG_<NAME> and SHALL refuse exposure if any reachable template can reference that name.
- R1-5: IF a param name shadows a Task special variable or sensitive env name, THEN the system SHALL refuse the task.
## Reload / approval
- R2-1: WHEN a definition digest differs from the approved digest, the system SHALL stage it and keep serving the approved generation.
- R2-2: IF files change after approval, THEN the worker SHALL return STALE_GENERATION and run nothing.
- R2-3: Repo content SHALL NOT grant privilege; the stricter of sidecar and operator policy applies.
- R2-4: Includes that are remote or resolve outside root SHALL be refused.
## Reachability
- R3-1: IF an allowed task can reach a denied task by any edge kind, THEN the system SHALL withhold it and report the path.
- R3-2: IF a task reference is not statically resolvable, THEN the system SHALL withhold the caller.
- R3-3: WHEN a task shells out opaquely, the system SHALL label it opaque in review and lint.
## Dry-run / plans
- R4-1: The system SHALL NOT call go-task dry-run or evaluate sh: vars, status or preconditions outside a worker run.
- R4-2: WHEN a mutating (non-direct) or destructive tool is called, the system SHALL execute nothing and return a plan.
- R4-3: No tool SHALL accept dry_run, force or confirm; approval SHALL exist only on the approver-credentialed CLI path.
## Generations
- R5-1: tools/list and tools/call SHALL resolve from one immutable registry snapshot.
- R5-2: A call SHALL atomically acquire its generation; after unmount returns no new call SHALL start.
- R5-3: WHEN a generation is swapped, its pending plans SHALL become invalid.
## Operations
- R-op-1: Audit write failure SHALL refuse mutating/destructive calls.
- R-op-2: Output SHALL be capped (head+tail) and secret_env values redacted.
