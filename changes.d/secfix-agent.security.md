- An agent keeps what belongs to a run (how it was started and how to
  cancel it, who gets its approval and report events, the tools its
  AG-UI frontend defines) for the user's session. Before, it kept them
  for the session's id alone, and two users may each have a session of
  the same id: a supervisor who ran in a session of her own with the id
  of another caller's could have that caller's activity recorded as a
  chat of hers, make its `wait` fail and its cancel do nothing, read its
  approval and report events in her own AG-UI stream, and have her
  frontend's tool offered to the model in the other caller's run. A run
  that was refused no longer leaves its registration in memory, and an
  AG-UI stream has the events of its own run only.
- The signs of a prompt injection a call is marked with
  (`suspected_injection`, the journal's `AGENT_SUSPECTED_INJECTION`, the
  proposal's warnings), and those of a diagnosis report handed over
  with a task, are found where the model's `custos_notice` finds them:
  without invisible characters, with a line break written as `\n` in
  JSON text read as one, and a role marker (`system:`) on any line.
  Before, a zero-width character in a word or a role marker on a line
  after the first got the model its notice and the approver no warning.
- A paused agent is paused when its process starts again (after its
  idle exit, a crash or a restart of its service), until it is resumed:
  the agent keeps the pause in its state directory
  (`/var/lib/agents/<name>/paused.json`), and a kept pause that cannot
  be read is a pause. Before, the agent's own pause was gone with the
  process: the gateway still denied a paused agent's tool calls, but
  the model was called again, and an agent the gateway has no data for
  was not paused at all.
- A model server's error message is kept as one line of at most 300
  characters, without control characters, in the journal (`model.call`,
  `invocation.end`), the activity's `reason` and AG-UI's `RUN_ERROR`.
  Before, all of it was kept, whatever its length, also in
  `activities.json`.
- `POST /v1/activities` refuses a delegating agent's trace (`400`) whose
  `root_agent` is no agent name or whose `root_activity` or
  `parent_activity` is no activity id (letters, digits, `-`, `_`, `.`,
  at most 128 bytes). Before, they were recorded and shown as sent.
- A diagnosis report handed over with a task is given to the model in a
  block that no text of the report can end. A call's proposal that is
  too long for the gateway loses the model's own text (its impact, then
  steps) before the host's warnings of a suspected prompt injection,
  where it lost warnings first. And a playbook run gives a caller's
  additional prompt as "The caller adds", where it said "The
  administrator adds" whoever the caller was.
