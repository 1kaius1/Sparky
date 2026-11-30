---
paths:
  - "agent/**"
  - "cmd/sparky-agent/**"
  - "internal/agentproto/**"
  - "internal/agentconn/**"
  - "docs/AGENT.md"
  - "deploy/systemd/sparky-agent.service"
  - "scripts/*agent*"
  - "scripts/packaging/**"
---

# Agent rules

Loaded when working on `cmd/sparky-agent`, `agent/`, the agent protocol or the
agent's packaging. General Go style and workflow rules still come from
`CLAUDE.md`; the agent-specific conventions follow. The wire protocol's design
is in the `ARCHITECTURE.md` Protocol section.

The agent's conventions are in `docs/AGENT.md`, which loads automatically when you
work under `agent/`. When you work on `cmd/sparky-agent`, the protocol, or agent
packaging without opening a file under `agent/`, read the relevant section first
(`grep -n '^## ' docs/AGENT.md`).
