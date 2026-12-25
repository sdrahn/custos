package openshell

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Another agent program in OpenShell: its own binaries, model, paths and
// token variable, in the same policy and profile shapes.
func TestSandboxOfAnotherProgram(t *testing.T) {
	s := Sandbox{
		Name:       "coder",
		GatewayURL: "https://mcp-gateway.example.com/mcp",
		Binaries:   []string{"/usr/local/bin/claude", "/usr/bin/curl"},
		Models:     []Endpoint{{"api.anthropic.com", 443}},
		TokenEnv:   "MCP_GATEWAY_TOKEN",
		ReadWrite:  []string{"/workspace"},
		Landlock:   "best_effort",
	}
	b, err := s.Policy()
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Filesystem struct {
			ReadOnly  []string `yaml:"read_only"`
			ReadWrite []string `yaml:"read_write"`
		} `yaml:"filesystem_policy"`
		Landlock map[string]string
		Rules    map[string]struct {
			Endpoints []map[string]any
			Binaries  []map[string]string
		} `yaml:"network_policies"`
	}
	if err := yaml.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	m := p.Rules["model"]
	if len(m.Endpoints) != 1 || m.Endpoints[0]["host"] != "api.anthropic.com" || m.Endpoints[0]["protocol"] != nil {
		t.Errorf("model rule %+v\n%s", m, b)
	}
	if len(m.Binaries) != 2 || m.Binaries[0]["path"] != "/usr/local/bin/claude" || m.Binaries[1]["path"] != "/usr/bin/curl" {
		t.Errorf("binaries %v", m.Binaries)
	}
	if !slices.Equal(p.Filesystem.ReadWrite, []string{"/workspace"}) || len(p.Filesystem.ReadOnly) != 4 || p.Landlock["compatibility"] != "best_effort" {
		t.Errorf("filesystem and landlock:\n%s", b)
	}

	b, err = s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		ID          string
		Binaries    []string
		Credentials []struct {
			EnvVars []string `yaml:"env_vars"`
		}
		Endpoints []map[string]any
	}
	if err := yaml.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if f.ID != ProfileID("coder") || !slices.Equal(f.Binaries, s.Binaries) || f.Credentials[0].EnvVars[0] != "MCP_GATEWAY_TOKEN" ||
		f.Endpoints[0]["host"] != "mcp-gateway.example.com" || f.Endpoints[0]["port"] != 443 {
		t.Errorf("profile:\n%s", b)
	}
}

// Without models there is no model rule, and without a gateway URL
// neither the policy nor the profile is made.
func TestSandboxEdges(t *testing.T) {
	b, err := Sandbox{Name: "x", GatewayURL: "https://gw.example.com/mcp"}.Policy()
	if err != nil || bytes.Contains(b, []byte("model")) {
		t.Errorf("policy without models: %v\n%s", err, b)
	}
	if _, err := (Sandbox{Name: "x"}).Policy(); err == nil {
		t.Error("policy without a gateway URL")
	}
	if _, err := (Sandbox{Name: "x"}).Profile(); err == nil {
		t.Error("profile without a gateway URL")
	}
}

// A model endpoint is not the gateway's: the model's rule would open it
// beside the profile's, uninspected (security review of 1.0.0, O2). The
// gateway's host on another port is a model's, as with both on the
// sandbox's host.
func TestSandboxModelIsNotTheGateway(t *testing.T) {
	for _, c := range []struct {
		what, url string
		m         Endpoint
		err       string
	}{
		{"the gateway's endpoint", "https://gw.example.com:8443/mcp", Endpoint{"gw.example.com", 8443}, "the gateway's endpoint"},
		{"in another case, with a dot", "https://gw.example.com:8443/mcp", Endpoint{"GW.Example.com.", 8443}, "the gateway's endpoint"},
		{"a dot in the gateway URL", "https://gw.example.com.:8443/mcp", Endpoint{"gw.example.com", 8443}, "the gateway's endpoint"},
		{"the scheme's port", "https://gw.example.com/mcp", Endpoint{"gw.example.com", 443}, "the gateway's endpoint"},
		{"no port", "https://gw.example.com:8443/mcp", Endpoint{"gw.example.com", 0}, "the gateway's endpoint"},
		{"a glob over the gateway", "https://gw.example.com:8443/mcp", Endpoint{"*.example.com", 8443}, "the gateway's endpoint"},
		{"the address in another form", "https://10.0.0.1:8443/mcp", Endpoint{"::ffff:10.0.0.1", 8443}, "the gateway's endpoint"},
		{"both on the host, one port", "https://127.0.0.1:8443/mcp", Endpoint{HostAlias, 8443}, "the gateway's endpoint"},
		{"every host", "https://gw.example.com:8443/mcp", Endpoint{"*", 0}, "not only wildcards"},
		{"every host on a port", "https://gw.example.com:8443/mcp", Endpoint{"**", 443}, "not only wildcards"},
		{"no host", "https://gw.example.com:8443/mcp", Endpoint{"", 443}, "not only wildcards"},
		{"both on the host, two ports", "https://127.0.0.1:8443/mcp", Endpoint{HostAlias, 8008}, ""},
		{"the gateway's host, another port", "https://gw.example.com:8443/mcp", Endpoint{"gw.example.com", 443}, ""},
		{"another host, the gateway's port", "https://gw.example.com:8443/mcp", Endpoint{"models.example.com", 8443}, ""},
		{"a glob beside the gateway", "https://gw.example.com/mcp", Endpoint{"*-aiplatform.googleapis.com", 443}, ""},
	} {
		for _, inspect := range []bool{true, false} {
			s := Sandbox{Name: "x", GatewayURL: c.url, Models: []Endpoint{{"api.example.org", 443}, c.m}, InspectModels: inspect}
			b, err := s.Policy()
			switch {
			case c.err == "" && (err != nil || !bytes.Contains(b, []byte(c.m.Host))):
				t.Errorf("%s (%+v): %v\n%s", c.what, c.m, err, b)
			case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err) || !strings.Contains(err.Error(), "model endpoint")):
				t.Errorf("%s (%+v, inspected %v): %v, want an error with %q", c.what, c.m, inspect, err, c.err)
			}
		}
	}
}
