- The Go package `github.com/sdrahn/custos/pkg/openshell` makes
  OpenShell's sandbox policy and the gateway token's provider profile
  from a `Sandbox` the caller fills, and a developer workstation's
  gateway-wide policy from a `Workstation`, for a program other than
  Custos that runs agents behind mcp-gateway, such as a Kubernetes
  controller (#390). It reads no configuration of Custos. It was
  `internal/openshell`, which other modules cannot import; Custos's own
  agents get the same policies and profiles as before.
