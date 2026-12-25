- The templates `service-doctor`, `patch-pilot` and `chain-fixer`: their
  `config-lifecycle` permission for `change_unit_state` names services
  only (`name: '^[A-Za-z0-9][A-Za-z0-9:_.-]*\.service$'`): no target,
  socket or timer, and no instance of a template such as the agents' own
  units. Before, it named the action only, so that once a person had
  promoted `config-lifecycle` the gateway's policy would have let the
  agent start `rescue.target` or restart another agent's unit without an
  approval.
  An agent created from one of these templates before keeps its old
  permission: `agent-admin compare NAME` shows the difference and
  `agent-admin apply-template NAME --permissions` gives it the
  template's.
- The gateway's policy never lets an agent change the state of one of
  Custos's or the gateway's own units (`change_unit_state` on a name
  that begins with `mcp-`, `custos-`, `agent` or `openshell`) without an
  approval. Before, an `autonomous` permission or one of a promoted
  category that did not name its units covered `mcp-gateway.service`
  too.
- A promoted category whose envelope has no window is supervised at all
  times. Before, the gateway's policy let it act without an approval at
  any time; `agent-admin promote` has always refused such an envelope,
  so only agent data edited by hand had one.
- A subject `agent-…` that reaches the gateway over anything but its
  socket or its HTTPS listener is denied everything. Before, the policy
  treated it as no agent, and it had what the gateway's roles gave it.
- The calls of a promoted category's permission that names a server
  without a tool are offered to the gateway's approvers for review, as
  the others are. Before, they got no review item.
- The gateway's policy takes `paused` in an agent's data as a pause
  whatever its value, unless it is `false`. `agent-admin pause` writes
  `true`; a value written by hand, such as `"true"`, was no pause
  before.
