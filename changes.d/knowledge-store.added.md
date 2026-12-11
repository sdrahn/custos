- A store of learnings behind the gateway: the server `knowledge`
  (`/usr/share/custos/gateway/servers.d/knowledge.yaml`, run as
  `custos-knowledge`). A learner proposes a learning from finished
  activities whose diagnosis report a person confirmed; agents find it
  (`knowledge__search`) only after a person approved it with
  `agent-admin knowledge approve`, for 90 days. `agent-admin knowledge`
  lists, shows, approves, rejects and expires learnings, recorded with
  the person's name.
