- Two `agent-admin` commands that change the same agent's gateway data
  at the same time both hold: each takes the agent's lock
  (`/run/custos/lock`) and changes the data as it is then. Before,
  `promote` wrote the copy it had read before computing readiness, so a
  `pause`, a lower mode, fewer permissions or the evaluator's demotion
  made in those seconds was taken back without a word. `promote` checks
  the agent's mode and permissions again when it writes.
- The emergency stop holds until `release-all`, after a reboot too: the
  agents' units, the schedules' and the events' ask for the stop's flag
  before every start (`ExecCondition=agent-admin stopped`) and do not
  start while it is set or cannot be read. Before, enabled sockets and
  timers started the agents again at boot, and only the gateway still
  denied their calls.
- `agent-admin stop-all` exits with 1 and names a sandbox OpenShell did
  not stop, and stops the sandbox of an OpenShell agent whose
  `agent.yaml` does not load. Before, it ignored a failed stop, skipped
  such an agent, and exited with 0.
- `agent-admin create` refuses the name `clients`, whose account
  `agent-clients` is the group of the people who supervise agents, and
  any name whose user or group `agent-NAME` exists and is not an
  agent's. Before, an agent named `clients` ran in that group and could
  use every agent's socket.
- `agent-admin fence` sets the addresses a systemd agent may reach anew
  at every start: the unit's own allowances (`localhost`, an
  administrator's drop-ins) and the model endpoint's current addresses.
  Before, the addresses of earlier starts stayed allowed until the next
  boot, also when the lookup failed.
- `agent-admin promote` does not promote when `custos-demote.timer`
  cannot be enabled. Before, it promoted with a note, and nothing
  demoted the category automatically.
- `agent-admin pause` and `resume` write root's journal records
  `pause.set` and `pause.cleared`, besides the agent's own
  `agent.paused` and `agent.resumed`.
- `agent-admin delete` of an OpenShell agent whose `agent.yaml` does
  not load stops its relay and deletes its sandbox and its provider,
  which holds the gateway credential; it waits for the sandbox to be
  gone before the provider, and fails, naming it, for what OpenShell did
  not delete. Before, such an agent was deleted as a systemd agent, and
  a failed deletion in OpenShell went unsaid.
- `agent-admin edit` refuses a name that has no agent, where it made a
  directory with an `agent.yaml` that then passed for one.
- `agent-admin chat` starts every line of the agent's text with `| `,
  so no text can pass for one of the chat's own notes; the `\` in front
  of a line that looked like one is gone. Before, a character that
  shows as nothing in front of the `[` avoided that `\`. A script that
  reads the answer takes the lines that start with `|`.
- `agent-admin chat` no longer prints the link in a pending approval's
  note, which came from the agent: it names the approval and the tool,
  and where approvals are decided.
- `agent-admin openshell-setup` prints values from the gateway user's
  `gateway.toml` and file names from that user's home quoted, refuses a
  file there that has a second hard link, and copies at most 256 files
  of 8 MiB together into root's registration.
- `agent-admin check-token` follows no redirect from the token
  endpoint: the request carries the client's secret.
- `gateway.oauth.token_url` may be plain `http` only for `localhost` or
  a loopback address, no longer for `host.openshell.internal`, which
  names the host only inside a sandbox.
