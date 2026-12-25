# Security review of the whole of 1.0, before 1.0.0

A review of everything on `main` at `78cfd09` (1.0.0-rc4 and the
OpenShell changes after it), not of a difference between two versions
as [the review before 1.0.0-rc1](security-review-1.0.md) was: about
21 000 lines of Go, the Cockpit page, the gateway's policy, the SELinux
module, the units and the packaging. It records every finding, where it
was fixed, and what stays open.

The threat model and the yardstick are those of
[the 0.5 review](security-review-0.5.md): a compromised or
prompt-injected agent or model, a malicious tool output, a local user
without privileges (OpenShell's gateway user and the service accounts
among them), a client on an agent's socket with fewer rights than it
claims, and root on one host. New since 0.9 is `pkg/openshell`, a
public package that another program fills with its tenants' input.

Six reviewers who had not written the code each read one area in full:
the agent's process; identity, delegation, the knowledge store and the
journal; root's tools; OpenShell and the identity provider; the layer
that enforces (policy, SELinux, units, packaging); the Cockpit page.
The supply chain and CI were read separately. Each finding was checked
against the code before it was fixed, and each fix has a test that
fails without it.

**Where it stands.** No finding is high. Three are medium, and each
needs an attacker who is already inside: a compromised agent's process
and an administrator's click in Cockpit (C1, C2), or a supervisor with
access to an agent's socket (A1). All medium and low findings are fixed
in #430 to #436, except where the table says otherwise. The gateway's
default denial, pause and the emergency stop at the gateway, the
callers' identity, delegation, the seal, the units' sandboxing and the
SELinux confinement were traced and found sound (below).

**What the review did not cover.** mcp-gateway and OpenShell are
separate projects: where a conclusion depends on their behaviour, it
says so. Nothing ran on an installed system or in a browser during the
review; the fixes' functional checks ran in CI's virtual machines.

| Finding | Severity | Status |
|---|---|---|
| C1 Cockpit runs `systemctl` on units the agent names | medium | fixed (#436); for another host's agent see #437 |
| C2 Cockpit takes an activity's agent from the agent | medium | fixed (#436) |
| A1 run state by session id, not by user and session | medium | fixed (#433) |
| C3 Audit and "Decided today" by fields anyone writes | low | fixed (#436) |
| C4 review items without the hidden-character treatment | low | fixed (#436) |
| C5 cards move under the pointer | low | fixed (#436) |
| C6 the feedback form of an earlier report | low | fixed (#436) |
| A2 injection signs weaker for a handed report and for calls | low | fixed (#433) |
| A3 the host's pause forgotten at a restart | low | fixed (#433) |
| A4 a model server's error text unbounded | low | fixed (#433) |
| I2 a reviewed action's token covers later calls; the sample diluted | low | fixed (#435) |
| I3 one long line ends an OpenShell agent's records | low | fixed (#435) |
| I4 characters that do not show in a learning (K2 incomplete) | low | fixed (#435) |
| I5 an approval read without the gateway's audit mark | low | fixed (#435) |
| R1 no lock on an agent's gateway data | low | fixed (#434) |
| R3 journal reads unbounded, by fields anyone writes | low | fixed (#435) |
| R4 `stop-all` and a sandbox it did not stop; a reboot | low | fixed (#434) |
| R5 an agent named `clients` | low | fixed (#434) |
| R6 the network fence only adds addresses | low | fixed (#434) |
| R7 root reads the knowledge server's files unguarded | low | fixed (#435) |
| O1 spellings of a rule that reach the gateway | low | fixed (#431) |
| O2 model endpoints past the gateway's refusal | low | fixed (#431) |
| O3 `agent-admin chat`: agent text as one of its notes (R2 incomplete) | low | fixed (#434) |
| O4 `agent-admin chat` prints the agent's approval link | low | fixed (#434) |
| O5 `openshell-setup` prints a user's text to root's terminal | low | fixed (#434) |
| O6 `check-token` follows redirects with the client secret | low | fixed (#434) |
| E1 the templates' promoted unit changes name no unit | low | fixed (#432); existing agents: `apply-template` |
| E2 a category permission without a tool gets no review | low | fixed (#432) |
| S1 an accepted vulnerability whose reason had gone | low | fixed (#430) |
| info notes | info | below: fixed where it was cheap, else open |

## The medium findings

### C1 — Cockpit runs `systemctl` on units the agent names

*Where:* `cockpit/custos/agents.js` (`unitsOf`), `credentials.js`,
`common.js` (`systemctl`).

The page took the units for Stop, Start and Restart, and for the
restart after a stored credential, from the agent's own `/v1/status`
(`lifecycle.service`, `lifecycle.socket`) and ran `systemctl` on them
as root, without `--`. A compromised agent answered with another unit.
Stop then stopped that unit (`custos-demote.timer`, `mcp-gateway`),
reported no error, and left the agent running; Restart started any
unit; a value beginning with `-` was an option. The emergency stop was
not affected: `agent-admin stop-all` names Custos's units itself.

*Fix (#436):* the units are made from the agent's name and chosen by
what systemd says of them, after `--`. An agent that runs under none of
Custos's units (another host's, CONTRACT.md §3) gets no Stop or
Restart; the unit it names is shown as its statement. #437 describes a
way to offer them again: root finds the unit that serves the socket
from the kernel and systemd.

### C2 — Cockpit takes an activity's agent from the agent

*Where:* `cockpit/custos/common.js` (`loadActivities`), `approvals.js`
(`callOf`).

An activity object carries `agent`, and the page let it replace the
name of the socket it was read from. A compromised agent listed
activities as another agent's, and with that agent's activity id its
forged copy replaced the real one in the detail view: summary, report,
remediation plan. Feedback a person then recorded went to the other
agent's real report, which the person had not seen. An approval took
the "agent's account" from the first activity with its approval id,
whoever's.

*Fix (#436):* the socket's name wins; an approval takes a call only
from an activity of its own principal.

### A1 — run state by session id, not by user and session

*Where:* `internal/governance` (`Expect`, `Subscribe`),
`internal/clienttools`, `internal/agui`, `internal/launcher`.

Sessions are per user, so two callers may each have a session of the
same id. The governor's registration of the next run, the subscribers
of a session's events and a run's client tools were kept by the id
alone. A supervisor (a member of `agent-clients`) who used the id of
another caller's session, which `GET /v1/activities` shows, could have
root's activity recorded as her chat, make its `wait` fail and its
cancel do nothing while reporting success, read its approval and report
events in her own stream, and have her frontend's tool offered to the
model in the other caller's run. Agents and the bridge could not: they
choose no session. A reviewer's test showed the first for 200 of 200
activities.

*Fix (#433):* all three are kept by user and session; a registration is
removed when its request ends without a run; an AG-UI stream passes on
only its own run's events.

## The low findings

- **C3 — Audit and "Decided today"** (`audit.js`, `approvals.js`) read
  the journal by `AGENT_CONTRACT=1` and `AGENT_EVENT`, which every
  local user can write: forged rows under any agent's name, and enough
  of them pushed the real ones out of view. K1's fix had not reached
  the page. *Fix (#436):* only records journald attributes to an
  agent's unit, root, the knowledge server or the gateway, selected in
  the query and checked again.
- **C4 — review items** showed arguments without the treatment of
  hidden and bidirectional characters that pending approvals have (M1
  of review 0.5). *Fix (#436).*
- **C5 — cards** were rebuilt on a timer, so a click could land on the
  card that moved up, and a typed reason was lost. *Fix (#436):* cards
  keep their place, new ones come last, decisions are held for half a
  second after a change. Approving a learning still asks for no
  confirmation (open).
- **C6 — the feedback form** was kept per activity and not rebuilt for
  a second report, so a verdict by hypothesis id could go to another
  text. *Fix (#436).*
- **A2 — injection signs.** A handed-over report and the per-call
  suspicion were scanned in text prepared less thoroughly than the
  model's notice: a zero-width character, or a role marker on a later
  line, raised the notice and no warning for the approver (D1's fix,
  and P6 of review 0.6). *Fix (#433):* one preparation for both.
- **A3 — the host's pause** was in memory only: after the idle exit, a
  crash or a restart the agent took activities and called its model
  again. The gateway still denied its tools where it had the agent's
  data. *Fix (#433):* the pause is kept in the state directory; a kept
  pause that cannot be read is a pause.
- **A4 — a model server's error text** went unbounded into the journal,
  the activity's reason and `activities.json`. *Fix (#433).*
- **I2 — the review of autonomous actions.** A verdict was kept by
  activity and call, which come from the agent's own progress token: a
  token sent again made later calls count as reviewed. Actions only the
  agent recorded were merged into the weekly sample unmarked, so twenty
  newer ones displaced a real one and their verdicts counted. *Fix
  (#435):* a verdict is for one call, by the gateway's decision id;
  agent-only actions are marked, stand beside the sample and do not
  count as reviews.
- **I3 — the relay.** A line of more than 1 MiB from the sandbox ended
  the reader, and the loop then waited for a log command that could no
  longer write: no further record of that agent reached the journal,
  while the unit looked well. *Fix (#435).*
- **I4 — a learning's text** could hold characters that do not show and
  are not in the category K2's fix refused (variation selectors,
  fillers, the Braille blank, line separators), which also hid a copied
  quote from the check for copies. *Fix (#435).*
- **I5 — approval decisions** were read from the gateway's unit without
  requiring its audit mark, as results, reviews and rate caps do. *Fix
  (#435).* The gateway's records are still believed by its unit; a
  server it runs in that unit's control group could write one (open:
  it depends on mcp-gateway, whose servers run in units of their own as
  far as this repository shows).
- **R1 — an agent's gateway data** was read, changed and written with
  no lock. `promote` reads it, reads the journal for seconds, and wrote
  its stale copy: a pause, a lowered mode or a demotion made meanwhile
  was undone, though it had reported success. *Fix (#434):* a lock from
  the read to the rename; `promote` checks again when it writes.
- **R3 — journal reads** by root's tools fetched every record with an
  agent's name and dropped the untrusted ones afterwards, with no bound
  and no timeout. A local user who filled the journal could keep the
  demotion evaluator from demoting anything. *Fix (#435):* the trusted
  fields are in the query; a read ends after 2 minutes or 256 MiB; one
  agent's failure does not stop the others. The same bound closes K6's
  note on `outcomes`.
- **R4 — the emergency stop.** `stop-all` discarded a failed stop of an
  OpenShell sandbox and skipped an agent whose `agent.yaml` did not
  load, and still exited 0. After a reboot, enabled sockets and timers
  started agents again; the gateway's flag still denied their tools.
  *Fix (#434):* the failure is reported; the units ask for the flag
  before every start and do not start while it is set or unreadable.
- **R5 — an agent named `clients`** got the account `agent-clients`,
  whose primary group is the existing group of that name: the
  supervisors' group. *Fix (#434):* the name is reserved, and `create`
  refuses a name whose account exists and is not an agent's.
- **R6 — the network fence** set `IPAddressAllow` without a reset, so
  the addresses of earlier starts stayed allowed until a reboot, also
  after an administrator moved the agent to a model on the host. *Fix
  (#434):* a reset, the unit's own allowances and the administrator's
  drop-ins, then the current addresses, at every start.
- **R7 — root's `agent-admin knowledge`** read entries in the knowledge
  server's own directory with no guard against a link, a FIFO or a
  large file, and approved whatever text was there at that moment,
  recording the id only. *Fix (#435):* a guarded read, a digest of the
  text in the record, and `approve --digest`. K5 stays open, but is now
  closable: `search` could require root's record and its digest.
- **O1, O2 — `pkg/openshell`.** `Workstation.Policy` refuses a rule
  that reaches the gateway's endpoint, but accepted other spellings of
  it: a trailing dot, glob syntax Go's matcher lacks, an address in
  another notation or as an IPv4-mapped prefix, a 0 in the ports, a
  host together with exactly the gateway's address. Model endpoints did
  not go through the check. Such a rule reaches the gateway past the
  MCP inspection; the token is not sent there. *Fix (#431):* hosts are
  compared normalised and have one way to be written; models are
  checked as rules are. How OpenShell's own matcher reads a host was
  not verified, so the check is strict on this side.
- **O3, O4 — `agent-admin chat`.** A character that does not show, of a
  category the earlier fix did not list, let the agent's text start a
  line that read as one of the chat's own notes (R2 of the 1.0 review).
  The chat also printed the approval link from the agent's stream.
  *Fix (#434):* every line of the agent's text carries a mark; no link
  from the agent is printed.
- **O5 — `openshell-setup`** printed values from the gateway user's
  `gateway.toml` and file names from its home to root's terminal
  unquoted. *Fix (#434),* with bounds on what is read from that home
  (O8).
- **O6 — `check-token`** followed redirects with the agent's client
  secret in its `Authorization` header. *Fix (#434).*
- **E1 — the templates** `service-doctor`, `chain-fixer` and
  `patch-pilot` gave the state change of units in `config-lifecycle`
  with the action constrained and no unit. Once a person promoted the
  category, that was every unit: `rescue.target`, the gateway, another
  agent's. *Fix (#432):* the permission names plain services; the
  policy never lets a change of Custos's or the gateway's own units
  pass without an approval. An agent made from these templates before
  keeps its permission until `agent-admin apply-template NAME
  --permissions`. A warning in `promote` for a state-changing
  permission without an argument constraint is open.
- **E2 — a category permission that names no tool** was autonomous once
  promoted but got no review item from the gateway's approvers. *Fix
  (#432).*
- **S1 — an accepted vulnerability.** The build accepted GO-2026-6974
  (OpenTelemetry SDK 1.45.0) until the move to Go 1.26, which had
  happened. *Fix (#430):* 1.47.0; no vulnerability is accepted.

## Info notes

Fixed on the way:

- A pause is any value of `paused` that is not `false`; an `agent-*`
  subject on a transport other than the socket or the HTTPS listener
  is denied; a bounded category without a window never acts by itself
  (the second half of L9 of review 0.5) (#432).
- A trace's root and parent activity must have the form of what they
  name; a handed-over report's block cannot be ended by its text; a
  proposal too long for the gateway keeps the host's warnings before
  the model's text (#433).
- `promote` refuses when the demotion evaluator cannot be enabled;
  `pause` and `resume` write root's records; `delete` of an OpenShell
  agent with a broken configuration removes its sandbox and provider;
  `edit` refuses a name that has no agent; `token_url` over plain HTTP
  only for loopback, no longer for `host.openshell.internal` (#434).
- Cockpit calls a delegation chain self-asserted; its markdown renderer
  is bounded (L4 of review 0.5) (#436).

Open:

- **OPA's socket is not masked from agents** in `agent@.service`, and
  the mask of the control socket lapses when the gateway makes the
  socket anew. The boundary is the sockets' mode and group and SELinux,
  which hold; a functional check now tests it. Masking OPA's socket
  needs a rule in the SELinux module for a type that is mcp-gateway's.
- **Agents are separated from each other's files by ownership and
  modes only:** one SELinux type for all agents' configuration and
  state, which also labels root's `relay.secret`. Not exploitable as it
  is; a second layer for later.
- **The chain's root is the delegating agent's statement,** and
  delegation has no depth limit of its own. It gains no access: the
  gateway's audit has every link.
- **`HandedTo` is true** for the moments between a delegation call's
  start and the gateway's decision on it.
- **A caller whose uid has no name** is treated as an ordinary client.
  No way to cause that for an agent or the bridge was found.
- **Readiness believes the agent** for the incidents only it records (a
  limit reached, a cancel) and, where the gateway's approval names no
  tool, for the category. Root's new pause records are written; the
  readiness does not prefer them yet.
- **The person in root's records** is `SUDO_USER`, or what Cockpit
  says: one administrator can record under another's name.
- **An OpenShell agent's forward port** can be held by a local user, so
  the agent does not start. Its secret is safe.
- **While the emergency stop is set,** a connection to an agent's
  socket makes systemd retry the skipped service until the socket
  fails; `release-all` resets it.
- **`agent-admin chat`:** a terminal wraps a long line, and the wrapped
  rows carry no mark.
- **Names:** `clients` is refused at `create` and `check`; an agent of
  that name that exists still runs. An account in a directory service
  is not seen by the check.
- **`outcomes`** asks the journal by the agents' slice, systemd's
  default for the template; a site that moves the units empties it.
- **`report_diagnosis`** is outside `max_tool_calls`; `model.endpoint`
  may be plain HTTP to any host; ADK's `app:` session state is shared
  between users.
- **CI and releases:** actions are pinned by tag, not by commit; test
  jobs run install scripts from the network without a checksum; a
  release's files have checksums beside them and no signature. No
  workflow runs with write access on a fork's pull request.
- Unchanged from the 1.0 review: K4, K5 (see R7), D3, D4, D5, I1, I2
  (the Keycloak token lifetime), and the two items older than 1.0.

## Checked and found sound

- **The gateway's policy:** an agent's permissions come from its data
  only; nothing undefined ends in an allowance; pause and the emergency
  stop deny every call, read-only ones included, on both transports;
  the seal is ES256 over the agent's name and data; an agent cannot be
  an owner or name its approver.
- **Who is calling:** the uid is the kernel's (`SO_PEERCRED`), the name
  the host's; `X-Custos-Delegator` is believed from `custos-delegate`
  only; the relay sets the caller itself and sends its secret only to a
  listener that is root's; agents reach `/v1/activities` and nothing
  else.
- **Delegation and reports:** the target, the report's agent and the
  activity are checked before a path or URL is built; the writer's
  agent authorises a read; delegation lends no rights.
- **The journal:** an agent cannot write a field journald sets, nor a
  record root's readers take for root's; K1 holds for every reader in
  Go.
- **Root's tools:** names are checked before every use and cannot hold
  a separator, an option or a specifier; every command is an argument
  vector; files are written with their final mode and renamed; secrets
  come on stdin or in the environment, never on a command line.
- **The agent's process:** the gateway's token and the model's key
  reach no record, event, error or status; the model cannot choose a
  call id that is the host's; a frontend's tool cannot take a gateway
  tool's name; the notice for tool output cannot be imitated from
  inside it.
- **`pkg/openshell`:** no field can add a key to the policy or the
  profile; the token's endpoint is the gateway URL's own host.
- **SELinux and the units:** `agent_t` executes only the launcher, has
  no capability, writes only its state, and cannot connect to another
  agent's socket; no domain is permissive; `agent@.service` drops every
  capability and sees no other agent's socket. K3 of the 1.0 review
  holds.
- **Packaging:** no file is setuid or carries a capability; no
  scriptlet changes a file in `/etc` on an update; an emergency stop in
  effect survives one.
- **Cockpit:** no HTML is made from data; every privileged call is an
  argument vector; a secret goes on stdin; an approval's buttons act on
  the id their card was drawn from, and the approver is whoever the
  gateway sees.
