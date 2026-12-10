package openshell

import (
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/sdrahn/custos/internal/config"
)

// A Sandbox is what an agent's sandbox policy and its provider profile
// are made of: the programs that run, the places they may reach, and how
// the gateway's token gets to them. FromConfig makes it from an agent's
// agent.yaml; a caller that runs another agent program in OpenShell (a
// coding agent, say) fills it itself. A field left empty takes the value
// Custos's own agents use.
type Sandbox struct {
	// Name is the agent's name, in the names and descriptions of its
	// OpenShell objects.
	Name string
	// GatewayURL is mcp-gateway's MCP endpoint (gateway.url).
	GatewayURL string
	// Binaries are the programs that may reach the gateway and the model
	// (default: Launcher).
	Binaries []string
	// Models are the model endpoints, as OpenShell matches them (a host
	// may hold a wildcard: *-aiplatform.googleapis.com).
	Models []Endpoint
	// InspectModels keeps OpenShell's HTTP inspection of the model
	// endpoints (sandbox.openshell_inspect_model); without it they pass
	// uninspected, at the TCP level.
	InspectModels bool
	// TokenEnv is the variable that holds the gateway token in the
	// sandbox (default: TokenEnv).
	TokenEnv string
	// Refresh, when set, lets OpenShell mint and renew the gateway token
	// with the OAuth client credentials grant (gateway.oauth).
	Refresh *TokenRefresh
	// MCPVersions are the MCP revisions the programs may speak to the
	// gateway through OpenShell (default: MCPVersions).
	MCPVersions []string
	// ReadOnly are the paths the programs may read (default: /usr, /lib,
	// /lib64, /etc); ReadWrite, the paths they may also write, next to the
	// working directory (default: none).
	ReadOnly  []string
	ReadWrite []string
	// Landlock is OpenShell's landlock compatibility (default:
	// hard_requirement).
	Landlock string
}

// An Endpoint is a host and a port, as an OpenShell network rule names it.
type Endpoint struct {
	Host string
	Port int
}

// TokenRefresh is how OpenShell mints and renews the gateway token: the
// identity provider's token endpoint, the scopes to ask for, and how many
// seconds before expiry a new token is minted (0: OpenShell's default).
type TokenRefresh struct {
	TokenURL      string
	Scopes        []string
	RefreshBefore int
}

// FromConfig is the Sandbox of a Custos agent (CONTRACT.md §14, §16a).
func FromConfig(cfg *config.Config) (Sandbox, error) {
	s := sandboxOf(cfg)
	if cfg.Model.Provider == "openai" {
		m, err := hostPort(cfg.Model.Endpoint)
		if err != nil {
			return Sandbox{}, fmt.Errorf("model.endpoint: %w", err)
		}
		s.Models = []Endpoint{{m.host, m.port}}
	} else {
		s.Models = []Endpoint{{"generativelanguage.googleapis.com", 443}, {"*-aiplatform.googleapis.com", 443}}
	}
	return s, nil
}

// sandboxOf is FromConfig without the model endpoints, which the
// provider profile does not need.
func sandboxOf(cfg *config.Config) Sandbox {
	s := Sandbox{Name: cfg.Name, GatewayURL: cfg.Gateway.URL, InspectModels: cfg.Sandbox.OpenShellInspectModel}
	if o := cfg.Gateway.OAuth; o != nil {
		s.Refresh = &TokenRefresh{TokenURL: o.TokenURL, Scopes: o.Scopes, RefreshBefore: o.RefreshBefore}
	}
	return s
}

func orDefault[T any](v, def []T) []T {
	if len(v) == 0 {
		return def
	}
	return v
}

func orString(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func binaries(paths []string) []binary {
	b := make([]binary, len(paths))
	for i, p := range paths {
		b[i] = binary{p}
	}
	return b
}

// Policy is the sandbox policy (OpenShell policy schema v1). The programs
// run as OpenShell's unprivileged sandbox user, which owns the sandbox's
// working directory.
func (s Sandbox) Policy() ([]byte, error) {
	if _, err := hostPort(s.GatewayURL); err != nil {
		return nil, fmt.Errorf("gateway.url: %w", err)
	}
	// The gateway's rule comes with the provider (Profile): OpenShell adds
	// the profile's endpoint, with the credential bound, when the provider
	// is attached, and refuses a second rule for the same endpoint.
	rules := map[string]rule{}
	// The model endpoints, for the programs only. Uninspected by default:
	// the connection passes through at the TCP level, and OpenShell's
	// proxy neither parses nor relays the model's requests and answers,
	// the agent's largest and longest (calls that ended in EOF through
	// it, #274). Its rule allows every request anyway (access: full).
	// InspectModels keeps OpenShell's HTTP inspection, with its
	// per-request records.
	var models []endpoint
	for _, m := range s.Models {
		if s.InspectModels {
			models = append(models, endpoint{Host: m.Host, Port: m.Port, Protocol: "rest", Enforcement: "enforce", Access: "full"})
		} else {
			models = append(models, endpoint{Host: m.Host, Port: m.Port})
		}
	}
	if len(models) > 0 {
		rules["model"] = rule{Name: "model", Endpoints: models, Binaries: binaries(orDefault(s.Binaries, []string{Launcher}))}
	}
	fs := map[string]any{
		"include_workdir": true,
		"read_only":       orDefault(s.ReadOnly, []string{"/usr", "/lib", "/lib64", "/etc"}),
	}
	if len(s.ReadWrite) > 0 {
		fs["read_write"] = s.ReadWrite
	}
	p := map[string]any{
		"version":           1,
		"filesystem_policy": fs,
		"landlock":          map[string]any{"compatibility": orString(s.Landlock, "hard_requirement")},
		"process":           map[string]any{"run_as_user": "sandbox", "run_as_group": "sandbox"},
		"network_policies":  rules,
	}
	return yaml.Marshal(p)
}

// Profile is the provider profile that binds the gateway token to the
// gateway's endpoint only. Attaching the provider adds this endpoint to
// the sandbox's network policy, for the programs only.
func (s Sandbox) Profile() ([]byte, error) {
	gw, err := hostPort(s.GatewayURL)
	if err != nil {
		return nil, fmt.Errorf("gateway.url: %w", err)
	}
	cred := map[string]any{
		"name": "gateway_token", "description": "OAuth access token whose subject is agent-" + s.Name,
		"env_vars": []string{orString(s.TokenEnv, TokenEnv)}, "required": true, "auth_style": "bearer", "header_name": "authorization",
	}
	if r := s.refresh(); r != nil {
		cred["refresh"] = r
	}
	mcp := map[string]any{"allow_all_known_mcp_methods": true, "versions": orDefault(s.MCPVersions, MCPVersions)}
	return yaml.Marshal(map[string]any{
		"id":           ProfileID(s.Name),
		"display_name": "mcp-gateway for agent " + s.Name,
		"description":  "Bearer token of agent-" + s.Name + " for mcp-gateway (custos)",
		"category":     "data",
		"credentials":  []map[string]any{cred},
		"endpoints":    []map[string]any{{"host": gw.host, "port": gw.port, "protocol": "mcp", "enforcement": "enforce", "mcp": mcp}},
		"binaries":     orDefault(s.Binaries, []string{Launcher}),
	})
}

// refresh is the gateway token's refresh metadata (see Refresh), or nil.
func (s Sandbox) refresh() map[string]any {
	o := s.Refresh
	if o == nil {
		return nil
	}
	r := map[string]any{
		"strategy":  "oauth2_client_credentials",
		"token_url": o.TokenURL,
		"material": []map[string]any{
			{"name": "client_id", "description": "OAuth client id of agent-" + s.Name, "required": true, "secret": false},
			{"name": "client_secret", "description": "OAuth client secret of agent-" + s.Name, "required": true, "secret": true},
		},
	}
	if len(o.Scopes) > 0 {
		r["scopes"] = o.Scopes
	}
	if o.RefreshBefore > 0 {
		r["refresh_before"] = fmt.Sprintf("%ds", o.RefreshBefore)
	}
	return r
}
