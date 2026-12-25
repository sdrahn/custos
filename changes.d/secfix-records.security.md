- A verdict of `agent-admin review` is for one call, by the gateway's
  decision id. An agent that sent the progress token of a reviewed call
  again had its later calls count as reviewed, and the verdict went to
  whichever call came last under the token. Where several calls ran
  under one activity and call, `review … --decision ID` says which.
- Actions only the agent recorded no longer push a call the gateway let
  through out of the week's review sample, and an `ok` on one no longer
  counts as a review in the readiness. `agent-admin review` marks them
  (`agent_only`) and lists them besides the sample; their verdicts are
  recorded with `AGENT_RECORDED_BY=agent`.
- Readiness takes an approval decision only from mcp-gateway's audit
  records (`"audit": true`), as it did for the gateway's other records.
- Readiness, the demotion evaluator, the review queue, `agent-admin
  feedback` and the knowledge server ask the journal for an agent's
  records by journald's trusted fields, and one read ends after 2
  minutes or 256 MiB. Before, they read everything written under the
  agent's name and dropped the rest afterwards, so a local user who
  filled the journal could keep `custos-demote` from demoting anything.
  An agent whose records cannot be read is reported as not evaluated;
  the others are evaluated as before.
- A line of more than 1 MiB in a sandboxed agent's output no longer
  stops its records: `agent-openshell-relay` passes the line over and
  says so in its unit's journal. Before, the relay stopped reading for
  good while the unit looked well.
- A learning's text may not hold characters that do not show: besides
  format characters, now also variation selectors (as after some
  emoji), fillers, the combining grapheme joiner, the Braille blank,
  line and paragraph separators, and private-use or unassigned code
  points. They hid a quote copied from a report from the check for it.
  A learning stored with one before cannot be approved again.
- `agent-admin knowledge approve` approves the text that was shown:
  `show` and `list` give each learning's `digest`, `approve --digest
  HEX` refuses a learning that changed since, and `knowledge.decided`
  records it (`AGENT_KNOWLEDGE_SHA256`). An approval checks the entry
  as `propose` does.
- `agent-admin knowledge` and the knowledge server read an entry only
  from a regular file of at most 256 KiB and follow no link. Before, a
  link or a FIFO in `/var/lib/custos/knowledge` (the server's account's
  directory) made root's `agent-admin knowledge` read another file or
  wait without end, and one bad file failed the whole list; now it is
  named on standard error and left out.
