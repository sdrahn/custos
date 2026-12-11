The first release candidate of Custos 1.0. Agents work in chains and
learn from what held up. `agent-admin chain create` sets up a triage
agent, a planner that takes a snapper snapshot before anything changes,
and a fixer. Each hands its work and its diagnosis report over to the
next, as an activity of its own. Cockpit's new Chains tab shows the
chains, their runs and who may hand over to whom. A learner agent
proposes learnings from finished activities whose report you confirmed.
Agents find a learning only after you approved it, in Cockpit's new
Learnings tab or with `agent-admin knowledge`. The delegation bridge no
longer needs the agents' users in `agent-clients`. Custos is built with
Go 1.26 and `golang.org/x/net` 0.64.0, so the vulnerabilities in
`x/net` that 0.9 accepted are fixed. The security review before 1.0
(`docs/security-review-1.0.md`) went through what changed since 0.9.0.

This is a release candidate: please test it, and report what you find
before 1.0.0. The contract is still version 1 (CONTRACT.md).

Upgrading from 0.9.x needs mcp-gateway 1.17.2 or later, as 0.9.18
already did. Configurations and gateway data stay as they are, except
for the one command below. To know:

- Run `agent-admin delegation-setup` once after the update. It replaces
  an unchanged copy of `agents.yaml` in `/etc/mcp-gateway/servers.d/`
  with the shipped one, and takes the agents' users out of
  `agent-clients`. `--check` shows what it would do.
- Learnings are off until you turn them on. Copy
  `/usr/share/custos/gateway/servers.d/knowledge.yaml` to
  `/etc/mcp-gateway/servers.d/`, reload the gateway and give agents the
  `knowledge` permissions (guide, chapter 9). The package adds the user
  `custos-knowledge` for its store.
- Building Custos needs Go 1.26. On SLES 16 and Leap 16 without it, add
  `devel:languages:go` for the build.
