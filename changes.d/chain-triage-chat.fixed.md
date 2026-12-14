- A chain's triage (`NAME-triage`) serves chat, in Cockpit and with
  `agent-admin chat`, and first looks for the learnings you approved
  (`knowledge__search`, read-only) where the gateway has the server
  `knowledge`. Before, it had no chat, so a chain could be started only
  with a task on the agent's socket, and its agents never used
  learnings. A chain created with 1.0.0-rc1 gets both with `agent-admin
  apply-template NAME-triage`, which also gives it the template's
  instruction again.
