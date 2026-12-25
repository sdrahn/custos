// Package openshell makes what NVIDIA OpenShell needs to run an agent
// program behind mcp-gateway: the sandbox policy, and the provider
// profile that binds the gateway's token to the gateway's endpoint only.
//
// A Sandbox is one agent's: its programs, the model endpoints and paths
// they may reach, and how the gateway's token gets to them. A Workstation
// is a Sandbox whose policy is OpenShell's gateway-wide one, for the
// sandboxes of a developer workstation (sdrahn/custos#390). Custos makes
// its own agents' Sandbox from their agent.yaml (internal/openshell);
// another program fills one itself. A field left empty takes the value
// Custos's own agents use.
//
// The package reads no configuration of Custos and is its only public
// Go API. Within the module's major version, names are added, never
// renamed or removed, and a policy or profile made from the same fields
// stays the same unless OpenShell needs it otherwise (CHANGELOG.md says
// when). Checked against OpenShell 0.1.11.
package openshell

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
)

// Custos's defaults, for a field left empty.
const (
	// Launcher is the program that reaches the gateway and the model in
	// Custos's sandbox image: the default of Sandbox.Binaries.
	Launcher = "/usr/libexec/custos/agent-launcher"
	// TokenEnv is the variable that holds the gateway token's placeholder
	// in the sandbox: the default of Sandbox.TokenEnv.
	TokenEnv = "AGENT_GATEWAY_TOKEN"
)

// HostAlias is the name a sandbox reaches the host by: a loopback host in
// a URL (localhost, 127.0.0.1, ::1) becomes it in the policy and profile.
const HostAlias = "host.openshell.internal"

// ProfileID is the provider profile's id for an agent: the default of
// Workstation.ProfileID.
func ProfileID(agent string) string { return "custos-gateway-" + agent }

// MCPVersions are the MCP protocol revisions the programs may speak to the
// gateway through OpenShell: the default of Sandbox.MCPVersions. The
// profile lets every known MCP method through OpenShell's MCP inspection
// (OpenShell requires rules or this for protocol mcp); the tools are
// mcp-gateway's to decide. OpenShell allows only 2025-11-25 unless they are
// listed, and answers a request with another Mcp-Protocol-Version 403.
var MCPVersions = []string{"2025-06-18", "2025-11-25"}

type endpoint struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
	Path string `yaml:"path,omitempty"`
	// Protocol and Enforcement: none for an uninspected (L4) endpoint.
	Protocol    string `yaml:"protocol,omitempty"`
	Enforcement string `yaml:"enforcement,omitempty"`
	Access      string `yaml:"access,omitempty"`
	// MCP: OpenShell inspects the traffic as MCP; which tools are allowed
	// is the gateway's decision, so every known MCP method may pass.
	MCP        map[string]any `yaml:"mcp,omitempty"`
	Credential *struct {
		Provider string `yaml:"provider"`
	} `yaml:"credential_binding,omitempty"`
}

type rule struct {
	Name      string     `yaml:"name"`
	Endpoints []endpoint `yaml:"endpoints"`
	Binaries  []binary   `yaml:"binaries"`
}

type binary struct {
	Path string `yaml:"path"`
}

// EndpointOf is a URL's host and port as an OpenShell rule names them: the
// scheme's port (443, or 80 for http) unless the URL names one, and a
// loopback host as HostAlias.
func EndpointOf(rawURL string) (Endpoint, error) {
	h, err := hostPort(rawURL)
	if err != nil {
		return Endpoint{}, err
	}
	return Endpoint{h.host, h.port}, nil
}

type hp struct {
	host, path string
	port       int
}

// hostPort reads a URL as OpenShell endpoint fields; a loopback host is
// the sandbox host's (HostAlias).
func hostPort(raw string) (hp, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return hp{}, fmt.Errorf("%q is not a URL", raw)
	}
	port := 443
	if u.Scheme == "http" {
		port = 80
	}
	if p := u.Port(); p != "" {
		if port, err = strconv.Atoi(p); err != nil {
			return hp{}, err
		}
		if port < 1 || port > 65535 {
			return hp{}, fmt.Errorf("%q: port %d is not a port", raw, port)
		}
	}
	h := u.Hostname()
	if h == "localhost" || (net.ParseIP(h) != nil && net.ParseIP(h).IsLoopback()) {
		h = HostAlias
	}
	path := u.EscapedPath()
	if path == "/" {
		path = ""
	}
	return hp{host: h, port: port, path: path}, nil
}
