- Delegation (`agents__delegate`) takes `wait: false`, which answers at
  once while the other agent works, and `report`, which hands over a
  diagnosis report of the chain as it was recorded. The bridge reads it
  from the agent that wrote it, only for an agent it handed work over to
  and only within the same chain. The other agent records it as
  `origin.report` and checks it for signs of a prompt injection like a
  tool's output: its approval items show the signs and the report. The
  chain templates use both: each step of a chain is now an activity of
  its own.
