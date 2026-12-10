package openshell

import (
	"bytes"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/sdrahn/custos/internal/config"
)

// An agent's policy and profile are its Sandbox's.
func TestFromConfig(t *testing.T) {
	for _, c := range []struct {
		name string
		cfg  func(*testing.T) *config.Config
	}{{"static token", cfg}, {"oauth", oauthCfg}} {
		s, err := FromConfig(c.cfg(t))
		if err != nil {
			t.Fatal(err)
		}
		if s.Name != "pp" || s.GatewayURL != "https://gw.example.com:8443/mcp" || len(s.Models) != 1 || s.Models[0] != (Endpoint{HostAlias, 8008}) {
			t.Errorf("%s: %+v", c.name, s)
		}
		if (s.Refresh != nil) != (c.name == "oauth") {
			t.Errorf("%s: refresh %+v", c.name, s.Refresh)
		}
		for _, f := range []struct {
			what        string
			fromCfg     func() ([]byte, error)
			fromSandbox func() ([]byte, error)
		}{
			{"policy", func() ([]byte, error) { return Policy(c.cfg(t)) }, s.Policy},
			{"profile", func() ([]byte, error) { return Profile(c.cfg(t)) }, s.Profile},
		} {
			a, err1 := f.fromCfg()
			b, err2 := f.fromSandbox()
			if err1 != nil || err2 != nil || !bytes.Equal(a, b) {
				t.Errorf("%s %s: %v %v\n%s\n%s", c.name, f.what, err1, err2, a, b)
			}
		}
	}
}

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
