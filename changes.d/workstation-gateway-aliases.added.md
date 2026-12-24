- `pkg/openshell`: `Workstation.GatewayAliases` names the gateway's
  other names and addresses (the short names of its Kubernetes Service,
  its ClusterIP). `Policy` refuses a rule that reaches the gateway by
  one of them, or by an endpoint without a host whose `allowed_ips`
  cover its address, as it refused a rule naming the gateway's host
  before. A rule's host that is no valid pattern is now refused, where
  it was let through (#421).
