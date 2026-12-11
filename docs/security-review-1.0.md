# Security review before 1.0.0

A focused review of what 1.0.0 changes since `v0.9.0`. It covers `main`
at `d966c9d`, and the fixes of its findings (#402–#406):

- delegation through the bridge `custos-delegate`, a diagnosis report
  handed over by reference, and hand-over without waiting (#384,
  #388);
- chains: `agent-admin chain create`, the planner's snapper snapshots,
  `chain planner on|off` and Cockpit's Chains tab (#383, #387);
- the knowledge store, its server `custos-knowledge` (`search`,
  `outcomes`, `propose`), the learner template, `agent-admin knowledge`
  and Cockpit's Learnings tab (#385, #386);
- `agent-admin delegation-setup`, which takes the agents' users out of
  `agent-clients`;
- changes to the model clients, the gateway client, AG-UI, the journal
  records, `agent-admin chat`, `agent-admin --help`, OpenShell's sandbox
  policy and `idp-client --apply`.

The threat model and the yardstick are those of
[the 0.5 review](security-review-0.5.md): a compromised or
prompt-injected agent or model, a malicious tool output, a local user
without privileges (OpenShell's gateway user among them), and root on
one host. New in 1.0 is text that one agent writes and another, or a
person, acts on: a diagnosis report handed down a chain, and a learning
that every agent may find once approved.

Three reviewers who had not written the changes read the difference
between the two versions, and the code it calls, each one area:
delegation, chains, the gateway and the model clients; the knowledge
store and the learner; `agent-admin`, OpenShell and Cockpit. The author
checked each finding against the code before fixing it, with a test for
each.

**Where it stands.** The medium finding K1 was in the knowledge store,
which no release has had; fixing it showed the same weakness in
readiness and feedback, which 0.x released. It is fixed for both. The
low findings are fixed before 1.0.0-rc1. The info notes are recorded
below; two of them were fixed on the way.

| Finding | Severity | Status |
|---|---|---|
| K1 | medium | fixed (#405), with readiness and feedback |
| K2 | low | fixed (#405) |
| K3 | low | fixed (#405) |
| R1 | low | fixed (#406) |
| R2 | low | fixed (#404) |
| D1 | low | fixed (#402) |
| D2 | low | fixed (#403) |
| K4–K6, D3–D5, I1–I3 | info | open, recorded below; part of K6 fixed (#405) |
| S1 | — | a data race in a module, fixed (#407) |

## K1 — medium — an agent's records by a field anyone can write

*Where:* `internal/knowledge/server/server.go`, `Outcomes` and
`source()`, at `d966c9d`.

The knowledge server took an `invocation.end` or `diagnosis.report` as
an agent's own when `SYSLOG_IDENTIFIER` was `agent-<name>`. That field,
like `AGENT_NAME`, is the writer's to choose: journald's native socket
is open to every local user and to every agent, and `custos-knowledge`
reads every journal. A later forged report for an agent's activity
replaced the agent's own, since the last report wins. Its evidence
could be flagged verified, so `propose` accepted it; the learner saw it
next to the person's genuine confirming feedback, a direct way to
inject the learner; and the proposal carried that real feedback in its
sources. Fifty forged ends pushed genuine outcomes out of what
`outcomes` returns. A person still decides on every learning, but the
guarantee of CONTRACT.md §9a (evidence the host verified, of that
agent's activity) rested on no trusted field.

*Found while fixing it:* `agent-admin readiness`, the demotion
evaluator and the review queue read an agent's records by `AGENT_NAME`
alone, and `agent-admin feedback` took the report whose hypotheses it
checks the same way. Any local user could write results, pauses or
reports that counted toward or against an agent's promotion. This was
released in 0.x.

*Fix (#405):* `readiness.ByAgent`, next to `ByRoot`: a record is the
agent's own only when journald's `_SYSTEMD_UNIT` is `agent@<name>.service`,
or `agent-openshell@<name>.service` with `_UID` 0 (the relay); the
identifier and the name must match as well. The knowledge server,
readiness, the review queue and feedback use it; root's records about an
agent are still checked with `ByRoot`. CONTRACT.md §9a and §10 say so.
Tests write forged records from a user, from root outside the unit, from
another agent's unit, from a user unit of the agent's name and without
trusted fields, and show that none counts; they fail without the fix.
The functional tests write forged records with `logger --journald` on an
installed system (`test/vm/sections/30-categories.sh`,
`55-knowledge.sh`).

## K2 — low — invisible characters in a learning

*Where:* `internal/knowledge/knowledge.go`, `Check` and `Copies`.

`Check` refused only C0 controls and DEL. Bidi overrides and isolates,
zero-width characters and C1 controls passed, so a learning could read
one way to the person approving it and another to the agents that find
it, and one zero-width character inside a quote hid it from `Copies`.
*Fix (#405):* every control character except the newline, and every
format character, is refused; `Copies` drops format characters before
comparing. Tested.

## K3 — low — the knowledge server's SELinux domain

*Where:* `selinux/custos.te`, `mcpsrv_knowledge_t`.

`corecmd_exec_bin` let the domain run any `bin_t` program, shells
included, where it runs only journalctl, which has a rule of its own;
`logging_read_all_logs` gave it every log type, where the journal needs
two. Both mattered only for a compromised server. *Fix (#405):*
`corecmd_search_bin` and `corecmd_read_bin_symlinks` for the lookup in
`PATH`, and no `logging_read_all_logs`. The functional tests run
`outcomes` and `propose` and look for denials of the domain.

## R1 — low — Cockpit's review buttons, made to report success

*Where:* `cockpit/custos/agents.js`, `report.js`;
`cmd/agent-admin/main.go`.

The activity and call Cockpit passes to `agent-admin review` and
`agent-admin feedback` come from the agent (its progress token, its
records), and went before the options. `agent-admin` takes options and
arguments in any order, and since 0.9 `COMMAND --help` exits with 0. An
agent in a promoted category that calls with the token `custos:-h/c1`
made "Should not have run" print the help: Cockpit said done, and
nothing was recorded or demoted. An activity `--reason=x` printed the
queue instead, with the same result; feedback on an activity `-h` said
"Recorded". The gateway's own review and the Demote button were not
affected.

*Fix (#406):* Cockpit passes the options first and the agent's values
after `--`; `agent-admin` takes `--help` only right after the command's
name, and is an error elsewhere; `review` refuses an activity or call
that is not an id, and readiness ignores a progress token whose parts
are not ids. Tested in `agent-admin`, readiness, Cockpit's smoke test
and the functional tests.

## R2 — low — `agent-admin chat` and the terminal

*Where:* `internal/admin/chat/chat.go`.

The chat printed what the agent wrote (text, tool names, approval links,
outcomes, errors) as it came, to the terminal of whoever ran it,
usually root. Escape sequences could rewrite or hide lines, set the
window title or write the clipboard (OSC 52), and plain line breaks
could forge the chat's own notes, such as an approval. Cockpit's chat
was not affected. *Fix (#404):* control characters, C1 and bidi
characters are shown escaped; a note stays one line; a line of agent
text shaped like a note gets a `\` in front. The guide says so. Tested.

## D1 — low — a handed-over report and the injection check

*Where:* `internal/launcher/activities.go`, `internal/governance`.

A diagnosis report handed over with a task went into the callee's
prompt as recorded, not as a tool result, so the signs of a prompt
injection were never looked for in it. A log line read by a chain's
triage could plant a plan that reached the fixer's approval with no
flag and no sign of where it came from. Approvals held; once the fixer's
category is promoted, the plan could act within its envelope.
*Fix (#402):* the report is checked with the same signs as a tool's
output, when the activity starts and before each of its calls; the
signs go into `origin.report`, the call, the journal records and the
gateway proposal's warnings, and the report is listed first in what
the model read before the call. CONTRACT.md §4, §7, §9 and §10 say so.
Tested end to end through the bridge.

## D2 — low — the model's call ids in the idempotency key

*Where:* `internal/openai/openai.go`, `internal/gateway/gateway.go`.

The id of a tool call came from the model and went into the progress
token and the gateway's idempotency key. Some OpenAI-compatible servers
repeat ids (`0`, `call_0`), and a compromised model can on purpose. A
repeated id in one activity made the gateway answer a later identical
call from the first one's cached result, or refuse a different one,
and paired results with the wrong calls in the history sent back. No
call ran twice and no key crossed agents; the harm was stale or refused
results. *Fix (#403):* every OpenAI call gets an id of the host's own,
and for every provider a call whose id is empty, repeated, or in the
host's own namespace gets a fresh one. Tested.

## Info notes

- **K4 — `propose` is read-only to the gateway, though it writes a
  proposal.** So the learner may call it without approval, in
  `advisory` mode. CONTRACT.md §9a documents this exception for the
  server `knowledge` and its tool `propose` only. Every proposal needs
  an outcome root confirmed, and a person decides; with K1 fixed, that
  bound rests on trusted fields. Open, by design.
- **K5 — the server's account can rewrite the approval state.** An
  approved entry is root's file, but its directory is
  `custos-knowledge`'s, so a compromised server could rename an
  entry over it with state `approved`. "No tool approves" rests on the
  server's code. Defence in depth for later: `search` could require
  root's `knowledge.decided` record. Open.
- **K6 — housekeeping.** The comment on the store's directory said 0750
  where it is 0700 (fixed, #405). The spec does not own
  `/var/lib/custos` and its `knowledge` directory, which tmpfiles makes.
  `outcomes` reads the journal since an unbounded time, so a user who
  floods it can make the server use much memory. Open.
- **D3 — `chain create` promotes the planner's snapshots.** Unless
  `--supervised-snapshots` is given, the snapshot category is bounded
  from the start, a departure from "supervised by default" decided for
  #383: a person runs the command, the promotion is recorded, and the
  envelope is narrow (the root configuration, 10 an hour). An injected
  triage can cause at most that many snapshots without approval. Open,
  by design.
- **D4 — one run per thread covers `/agui` only.** A person can start
  an activity on `/v1/activities` with the session of an AG-UI thread
  while a chat run is active. Agents and the bridge cannot (the bridge
  sends no session). Correctness, not escalation. Open.
- **D5 — the gateway client follows redirects** and sends the token on
  each hop. Unchanged since 0.9; the gateway's address is the
  administrator's, and under OpenShell the header holds a placeholder.
  Open.
- **I1 — `openshell-setup` and another user's process.** It looks up
  the users of running `openshell-gateway` processes in `/etc/passwd`.
  A process of a user known only through NSS (SSSD, LDAP) makes it stop
  until the process ends. Open.
- **I2 — a kept Keycloak token lifetime is not capped.** `idp-client
  --apply` without `--token-lifetime` keeps the replaced client's
  lifetime, unchecked against the hour it allows otherwise, and prints
  it. It needs a Keycloak administrator. Open.
- **I3 — the model endpoint is no longer inspected by default.**
  OpenShell now passes the model's traffic through at L4, where 0.9
  inspected it at L7 with full access;
  `sandbox.openshell_inspect_model` turns it back on. No restriction is
  lost, but OpenShell no longer records each model request. The model's
  host stays a way out for what the agent read, as before.

## S1 — a data race in SQLite

Not a finding of the review: the race detector found it in the tests of
D1's fix. `modernc.org/sqlite` 1.21.1, under ADK's session store, read
its mutex pool without the lock while another connection grew it.
*Fix (#407):* 1.29.0.

## Open, older than 1.0

- `sandbox.openshell_gateway` has no syntax check (review 0.8, S8).
- `gateway.oauth.token_url` may be plain HTTP on loopback, for tests
  (review 0.9).

## Checked and found sound

- **The bridge's identity:** `X-Custos-Delegator` is believed only from
  a caller that `SO_PEERCRED` names `custos-delegate`, and stripped from
  everyone else's requests; the bridge without it is refused. The
  OpenShell relay sets the caller itself and drops the client's.
- **Delegation lends no rights:** the callee runs as its own principal,
  with its own mode, permissions and approvals; the gateway enforces the
  target. Through the bridge an agent can only start and read
  activities. A gateway instance per principal (`isolation: principal`).
- **A report by reference:** the writer's agent authorises the read
  (the parent, the agent it was handed to, or its own); the callee takes
  `report` only from the bridge; the bridge checks the name, the
  activity and the chain before it builds a path, and passes on the
  report only. Access to a report needs a delegation call that ran.
- **SELinux:** `agent_t` cannot connect to another agent's socket, so a
  leftover `agent-clients` membership lets no agent reach another.
- **Chains:** creating them, the planner switch and promotions are
  root's commands; each agent may delegate to the next one only; the
  fixer cannot delegate, and its starts and restarts ask for approval
  until promoted, stop and disable always.
- **`delegation-setup`** replaces only an unchanged shipped
  `agents.yaml` (by its digest) and keeps an administrator's.
- **The knowledge store:** ids are checked on every read and write; a
  write goes to a new file renamed into place, so a planted link is
  replaced, not followed. Values passed to journalctl are validated and
  prefixed with their field. An agent cannot set an entry's state, its
  proposer or its dates, and `search` returns only approved entries that
  have not expired. Feedback is believed only from root.
- **Cockpit:** no HTML from data anywhere (`innerHTML`, `eval` and the
  like do not occur); links built from agent data are hash paths; every
  call of `agent-admin` is an argument vector, without a shell.
- **OpenShell's secrets** go to `openshell` in its environment, never on
  its command line; the profile and policy files hold none. The sandbox
  policy allows the model's endpoint to the agent's binary only.
- **Idempotency at the gateway** is per principal and key; the agent's
  host sets the key, not the model.
