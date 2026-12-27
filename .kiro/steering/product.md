# Product
tf2mcp mounts Taskfiles (taskfile.dev v3) as MCP tool namespaces. The product is the
safety and policy layer, not the exposure of tasks. When convenience conflicts with a
guarantee, the guarantee wins. When a guarantee cannot be made, say so in docs and output.

Operator can: mount an untrusted Taskfile, review exactly what it exposes, and know that
(1) models call only approved definitions with validated args, (2) consequential actions
need approval the model cannot give, (3) unmount revokes immediately.

Actors: operator (trusted), model/client (untrusted), repo writer (untrusted after
approval), task output (untrusted data).
