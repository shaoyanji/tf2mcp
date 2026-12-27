# Threat model
Actors: operator (trusted); model/client (untrusted, holds only the tool token, may be prompt-injected); repo writer (untrusted after approval, often the same model); task output (untrusted data).

Risks: (1) shell injection via Task text templating, including re-templating of passed values; (2) hot reload as privilege escalation; (3) name filters not covering reachability; (4) dry-run is not a boundary; (5) generation swaps that overpromise atomicity.

Limits, stated plainly:
- tf2mcp is not a sandbox. An approved task runs with the server user's OS privileges.
- A model with an unrestricted shell under the same UID can read credentials and bypass tf2mcp. Run tf2mcp under a separate UID.
- Static analysis cannot see inside scripts or binaries a task launches; such tasks are labeled opaque.
- A descendant that leaves its process group can survive a kill.
- `pinned` consistency has a small check-to-use race; scripts and sources outside pin_files are live.
- Secret redaction matches exact values only; encoded forms are not caught.
