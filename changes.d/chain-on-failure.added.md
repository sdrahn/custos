- `agent-admin chain create NAME --on-failure UNIT[,UNIT…]` starts the
  chain's triage when one of the units fails, and `agent-admin chain
  events NAME UNIT…|off` changes those units later. `agent-admin chains`
  and Cockpit's Chains tab show them (#415).
