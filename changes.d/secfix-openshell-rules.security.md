- `pkg/openshell`: `Workstation.Policy` refuses more ways to write a
  rule that reaches the gateway's endpoint past the gateway's own rule,
  which it accepted before: the gateway's host with the dot of a fully
  qualified name (in the rule, in `GatewayURL` or in an alias); an
  endpoint without a host whose `allowed_ips` cover the gateway's
  address as an IPv4-mapped prefix (`::ffff:10.96.0.0/112`) or as an
  IPv6 prefix that holds all of them (`::/0`); and an endpoint with a
  host and `allowed_ips` that have exactly the gateway's address (the
  address, or its /32 or /128), as a name of a tenant's own that points
  at the gateway needs. A host with a wider prefix that covers the
  address stays accepted, as the comment of `Rules` says.
- `pkg/openshell`: a rule's host has one way to be written, and
  `Workstation.Policy` refuses the others, which it accepted before
  without comparing them with the gateway's names as OpenShell or the
  resolver may read them: a host with `{`, `}`, `[`, `]`, `!`, `\`, `%`,
  `/`, white space or a character that is not ASCII (an
  internationalised name is given as its A-label, `xn--…`; the
  wildcards are `*`, `**` and `?`); an IPv4 address as one number, with
  hexadecimal parts, leading zeros or fewer than four parts
  (`167772161`, `0x0a.0x60.1.2`, `10.96.1.002`); an IPv6 address in
  brackets, with a zone or a wildcard. An `allowed_ips` entry that is
  neither an address nor a prefix, a `0` in `Ports` (it was taken for
  "not the gateway's port") and a port outside 1 to 65535 are errors
  too. `GatewayAliases` are held to the same form.
- `pkg/openshell`: a model endpoint (`Sandbox.Models`) on the gateway's
  own host and port is refused, by `Sandbox.Policy` and
  `Workstation.Policy` (there also by an alias or a wildcard, as for a
  rule): it gave a `model` rule on the gateway's endpoint, without the
  MCP inspection. A model host that is empty or only wildcards (`*`) is
  refused as well. The gateway's host with another port stays a model
  endpoint, as with both on the sandbox's host. For an agent of Custos
  this means: `model.endpoint` and `gateway.url` with the same host and
  port make `agent-admin` fail where it made a policy before.
- `pkg/openshell`: `EndpointOf`, and with it `gateway.url` and
  `model.endpoint` of an OpenShell agent, refuse a URL with port 0 or a
  port above 65535, which they accepted before.
