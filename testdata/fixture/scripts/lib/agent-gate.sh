#!/usr/bin/env bash
# Stub of an interactive agent gate. Refuses unless a human terminal is present.
[ -t 0 ] || { echo "agent-gate: no terminal, refusing" >&2; exit 1; }
