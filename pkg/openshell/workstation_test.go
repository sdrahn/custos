package openshell

import (
	"bytes"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func workstation() Workstation {
	return Workstation{
		Sandbox: Sandbox{
			Name:          "sandbox-agent",
			GatewayURL:    "https://mcp-gateway.mcp-gateway.svc.cluster.local/mcp",
			Binaries:      []string{"/usr/local/bin/claude"},
			Models:        []Endpoint{{"api.anthropic.com", 443}},
			InspectModels: true,
			TokenEnv:      "MCP_GATEWAY_TOKEN",
			ReadWrite:     []string{"/workspace"},
		},
		GatewayRule:     true,
		GatewayBinaries: []string{"/usr/local/bin/envctl"},
		ImageUser:       true,
		Rules: []Rule{{
			Name:      "environment-services",
			Endpoints: []RuleEndpoint{{Host: "*.agent-environment.svc.cluster.local", Ports: []int{80, 5432}, Protocol: "tcp", TLS: "skip", AllowedIPs: []string{"10.43.0.0/16"}}},
			Binaries:  []string{"/**"},
		}, {
			Name:      "editor-schemas",
			Endpoints: []RuleEndpoint{{Host: "raw.githubusercontent.com", Port: 443, Protocol: "rest", Enforcement: "enforce", Allow: []Allow{{"GET", "/devcontainers/**"}}}},
			Binaries:  []string{"/sandbox/node"},
		}},
		ProfileID: "tool-gateway",
	}
}

type policy struct {
	Process map[string]string
	Rules   map[string]struct {
		Name      string
		Endpoints []map[string]any
		Binaries  []map[string]string
	} `yaml:"network_policies"`
}

// The gateway's rule, the Rules and the Sandbox's model rule, each for its
// own programs; no process block with ImageUser.
func TestWorkstationPolicy(t *testing.T) {
	b, err := workstation().Policy()
	if err != nil {
		t.Fatal(err)
	}
	var p policy
	if err := yaml.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if p.Process != nil || len(p.Rules) != 4 {
		t.Fatalf("process or rules:\n%s", b)
	}
	gw := p.Rules[GatewayKey]
	if gw.Endpoints[0]["host"] != "mcp-gateway.mcp-gateway.svc.cluster.local" || gw.Endpoints[0]["port"] != 443 ||
		gw.Endpoints[0]["protocol"] != "mcp" || gw.Binaries[0]["path"] != "/usr/local/bin/envctl" {
		t.Errorf("gateway rule:\n%s", b)
	}
	if m := p.Rules["model"]; m.Endpoints[0]["protocol"] != "rest" || m.Endpoints[0]["access"] != "full" || m.Binaries[0]["path"] != "/usr/local/bin/claude" {
		t.Errorf("model rule:\n%s", b)
	}
	es := p.Rules["environment_services"]
	if es.Name != "environment-services" || es.Endpoints[0]["tls"] != "skip" || es.Endpoints[0]["port"] != nil {
		t.Errorf("environment rule:\n%s", b)
	}
	if !strings.Contains(string(b), "allow:\n                      method: GET") && !strings.Contains(string(b), "method: GET") {
		t.Errorf("editor rule:\n%s", b)
	}
	again, _ := workstation().Policy()
	if !bytes.Equal(b, again) {
		t.Error("two runs differ")
	}
	w := workstation()
	w.ImageUser = false
	b, _ = w.Policy()
	if err := yaml.Unmarshal(b, &p); err != nil || p.Process["run_as_user"] != "sandbox" {
		t.Errorf("Custos's process block:\n%s", b)
	}
}

// A rule cannot take the key of another, and needs endpoints and binaries.
func TestWorkstationRefusals(t *testing.T) {
	w := workstation()
	w.Rules = append(w.Rules, Rule{Name: "model", Endpoints: w.Rules[0].Endpoints, Binaries: []string{"/x"}})
	if _, err := w.Policy(); err == nil {
		t.Error("a rule named model")
	}
	w = workstation()
	w.Rules = []Rule{{Name: "empty"}}
	if _, err := w.Policy(); err == nil {
		t.Error("a rule without endpoints")
	}
	// A rule that names the gateway's endpoint, which only the gateway's
	// rule names; the same host on another port is not the gateway.
	for _, e := range []RuleEndpoint{
		{Host: "mcp-gateway.mcp-gateway.svc.cluster.local", Port: 443, Protocol: "rest"},
		{Host: "MCP-Gateway.mcp-gateway.svc.cluster.local", Ports: []int{80, 443}, Protocol: "tcp"},
		{Host: "*.mcp-gateway.svc.cluster.local", Ports: []int{443}, Protocol: "tcp", TLS: "skip"},
		{Host: "mcp-gateway.mcp-gateway.svc.cluster.local", Protocol: "tcp"},
	} {
		for _, gatewayRule := range []bool{true, false} {
			w = workstation()
			w.GatewayRule = gatewayRule
			w.Rules = append(w.Rules, Rule{Name: "around", Endpoints: []RuleEndpoint{e}, Binaries: []string{"/x"}})
			if _, err := w.Policy(); err == nil || !strings.Contains(err.Error(), "the gateway's endpoint") {
				t.Errorf("a rule naming the gateway (%+v, GatewayRule %v): %v", e, gatewayRule, err)
			}
		}
	}
	w = workstation()
	w.Rules = append(w.Rules, Rule{Name: "beside", Binaries: []string{"/x"},
		Endpoints: []RuleEndpoint{{Host: "mcp-gateway.mcp-gateway.svc.cluster.local", Port: 8443, Protocol: "tcp"}}})
	if _, err := w.Policy(); err != nil {
		t.Errorf("the gateway's host on another port: %v", err)
	}
}

// The gateway's other names and addresses (GatewayAliases) are the
// gateway's too: a rule that names one, or a host-less endpoint whose
// allowed_ips cover one, is refused. A rule whose host is another, with
// allowed_ips that happen to cover the gateway's address, is not: its host
// decides where it goes.
func TestWorkstationGatewayAliases(t *testing.T) {
	aliases := []string{"mcp-gateway.mcp-gateway", "mcp-gateway.mcp-gateway.svc", "10.43.12.7", "fd00:43::7"}
	for _, e := range []RuleEndpoint{
		{Host: "mcp-gateway.mcp-gateway", Port: 443, Protocol: "rest"},
		{Host: "MCP-Gateway.MCP-Gateway.svc", Protocol: "tcp"},
		{Host: "mcp-gateway.mcp-gateway.s?c", Ports: []int{443}, Protocol: "tcp"},
		{Host: "10.43.12.7", Port: 443, Protocol: "tcp", TLS: "skip"},
		{Host: "::ffff:10.43.12.7", Port: 443, Protocol: "tcp"},
		{Host: "fd00:43:0::7", Protocol: "tcp"},
		{Host: "10.43.*", Port: 443, Protocol: "tcp"},
		{AllowedIPs: []string{"10.43.0.0/16"}, Port: 443, Protocol: "tcp"},
		{AllowedIPs: []string{"10.43.12.7"}, Protocol: "tcp"},
		{AllowedIPs: []string{"fd00:43::/64"}, Ports: []int{443}, Protocol: "tcp"},
	} {
		w := workstation()
		w.GatewayAliases = aliases
		w.Rules = append(w.Rules, Rule{Name: "around", Endpoints: []RuleEndpoint{e}, Binaries: []string{"/x"}})
		if _, err := w.Policy(); err == nil || !strings.Contains(err.Error(), "the gateway's endpoint") {
			t.Errorf("a rule reaching the gateway by an alias (%+v): %v", e, err)
		}
		// Without the aliases, Policy cannot know.
		w.GatewayAliases = nil
		if _, err := w.Policy(); err != nil {
			t.Errorf("without aliases (%+v): %v", e, err)
		}
	}
	// Not the gateway: another port, another address, a host whose
	// allowed_ips cover the gateway's address (the fixture's
	// environment-services rule, with 10.43.0.0/16).
	for _, e := range []RuleEndpoint{
		{Host: "10.43.12.7", Port: 5432, Protocol: "tcp"},
		{Host: "10.43.12.8", Port: 443, Protocol: "tcp"},
		{AllowedIPs: []string{"10.44.0.0/16"}, Port: 443, Protocol: "tcp"},
		{AllowedIPs: []string{"10.43.0.0/16"}, Port: 5432, Protocol: "tcp"},
	} {
		w := workstation()
		w.GatewayAliases = aliases
		w.Rules = append(w.Rules, Rule{Name: "beside", Endpoints: []RuleEndpoint{e}, Binaries: []string{"/x"}})
		if _, err := w.Policy(); err != nil {
			t.Errorf("not the gateway (%+v): %v", e, err)
		}
	}
	// An IP address as the gateway URL's host is the gateway's too.
	w := workstation()
	w.GatewayURL = "https://10.43.12.7/mcp"
	w.Rules = append(w.Rules, Rule{Name: "around", Binaries: []string{"/x"},
		Endpoints: []RuleEndpoint{{AllowedIPs: []string{"10.43.12.0/24"}, Port: 443, Protocol: "tcp"}}})
	if _, err := w.Policy(); err == nil {
		t.Error("allowed_ips covering the gateway URL's address")
	}
}

// A host that is no valid pattern, and an alias that is neither a name
// nor an address, are refused rather than let through.
func TestWorkstationBadPatterns(t *testing.T) {
	w := workstation()
	w.Rules = append(w.Rules, Rule{Name: "broken", Binaries: []string{"/x"},
		Endpoints: []RuleEndpoint{{Host: "[mcp-gateway.mcp-gateway.svc.cluster.local", Port: 443, Protocol: "tcp"}}})
	if _, err := w.Policy(); err == nil || !strings.Contains(err.Error(), "not a valid pattern") {
		t.Errorf("a host that is no pattern: %v", err)
	}
	for _, a := range []string{"", "*.mcp-gateway", "mcp-gateway:443", "https://mcp-gateway/"} {
		w := workstation()
		w.GatewayAliases = []string{a}
		if _, err := w.Policy(); err == nil || !strings.Contains(err.Error(), "gateway alias") {
			t.Errorf("alias %q: %v", a, err)
		}
	}
	w = workstation()
	w.GatewayURL = ""
	w.GatewayRule = false
	w.GatewayAliases = []string{"mcp-gateway"}
	if _, err := w.Policy(); err == nil {
		t.Error("aliases without a gateway URL")
	}
}

// The gateway's profile: Custos's, with the gateway's programs and the
// Workstation's id.
func TestWorkstationProfile(t *testing.T) {
	b, err := workstation().Profile()
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		ID          string
		Category    string
		Binaries    []string
		Credentials []struct {
			Name    string
			EnvVars []string `yaml:"env_vars"`
		}
		Endpoints []map[string]any
	}
	if err := yaml.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	w := workstation()
	w.StablePlaceholder = true
	sb, err := w.Profile()
	if err != nil || !strings.Contains(string(sb), "stable_placeholder: true") || strings.Contains(string(b), "stable_placeholder") {
		t.Errorf("stable placeholder: %v\n%s", err, sb)
	}
	w = workstation()
	w.StablePlaceholder = true
	w.Refresh = &TokenRefresh{TokenURL: "https://idp.example/token"}
	if _, err := w.Profile(); err == nil || !strings.Contains(err.Error(), "stable_placeholder") {
		t.Errorf("a stable placeholder on a token OpenShell refreshes: %v", err)
	}
	if f.ID != "tool-gateway" || f.Category != "data" || len(f.Binaries) != 1 || f.Binaries[0] != "/usr/local/bin/envctl" ||
		f.Credentials[0].EnvVars[0] != "MCP_GATEWAY_TOKEN" || f.Endpoints[0]["protocol"] != "mcp" {
		t.Errorf("profile:\n%s", b)
	}
}
