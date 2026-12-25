package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/sdrahn/custos/internal/openshell"
	osh "github.com/sdrahn/custos/pkg/openshell"
)

// The spike's agent sb, as test/openshell/run-spike.sh writes it.
const sb = `version: 1
name: sb
description: OpenShell spike agent
model: {provider: openai, name: fake, endpoint: "http://127.0.0.1:8008/v1"}
instruction: You are a test agent.
gateway:
  url: "https://custos-gw.test:18443/mcp"
  servers: [custos-test]
  oauth: {token_url: "http://127.0.0.1:18445/token", client_id: agent-sb, refresh_before_seconds: 90}
limits: {max_invocation_seconds: 300}
interaction: {agui: true, client_tools: deny}
sandbox: {kind: openshell, openshell_gateway: openshell, openshell_driver: container}
`

type endpoint struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Protocol string `yaml:"protocol"`
	Access   string `yaml:"access"`
	TLS      string `yaml:"tls"`
	Rules    []struct {
		Allow osh.Allow `yaml:"allow"`
	} `yaml:"rules"`
}

type rule struct {
	Endpoints []endpoint `yaml:"endpoints"`
	Binaries  []struct {
		Path string `yaml:"path"`
	} `yaml:"binaries"`
}

func (r rule) paths() []string {
	var p []string
	for _, b := range r.Binaries {
		p = append(p, b.Path)
	}
	return p
}

func TestPolicy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sb")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.yaml"), []byte(sb), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := policy(dir, "/sandbox/headerprobe", "custos-gw.test:18461", "custos-gw.test:18462")
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Process  map[string]string `yaml:"process"`
		Policies map[string]rule   `yaml:"network_policies"`
	}
	if err := yaml.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if p.Process["run_as_user"] != "sandbox" {
		t.Errorf("process %v: the sandbox user, as Custos's policy", p.Process)
	}
	both := []string{openshell.Launcher, "/sandbox/headerprobe"}
	gw := p.Policies[osh.GatewayKey]
	if len(gw.Endpoints) != 1 || gw.Endpoints[0].Host != "custos-gw.test" || gw.Endpoints[0].Port != 18443 ||
		gw.Endpoints[0].Protocol != "mcp" || !reflect.DeepEqual(gw.paths(), both) {
		t.Errorf("gateway rule %+v", gw)
	}
	m := p.Policies["model"]
	if len(m.Endpoints) != 1 || m.Endpoints[0].Port != 8008 || m.Endpoints[0].Protocol != "" || !reflect.DeepEqual(m.paths(), both) {
		t.Errorf("the agent's model rule %+v: as Custos renders it (uninspected)", m)
	}
	lib := p.Policies["trusted_libraries"]
	if len(lib.Endpoints) != 1 || lib.Endpoints[0].Port != 18461 || lib.Endpoints[0].Protocol != "rest" || lib.Endpoints[0].TLS != "" ||
		len(lib.Endpoints[0].Rules) != 1 || lib.Endpoints[0].Rules[0].Allow.Method != "GET" ||
		!reflect.DeepEqual(lib.paths(), []string{"/sandbox/headerprobe"}) {
		t.Errorf("package index rule %+v", lib)
	}
	mi := p.Policies["model_inspected"]
	if len(mi.Endpoints) != 1 || mi.Endpoints[0].Port != 18462 || mi.Endpoints[0].Protocol != "rest" ||
		mi.Endpoints[0].Access != "full" || mi.Endpoints[0].TLS != "skip" {
		t.Errorf("inspected model rule %+v", mi)
	}
	if len(p.Policies) != 4 {
		t.Errorf("rules %v: gateway, model, trusted_libraries, model_inspected", len(p.Policies))
	}
}

// The profile the VM suite imports: the gateway's, under the given id, with
// stable_placeholder.
func TestProfile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sb")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.yaml"), []byte(sb), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := profile(dir, "custos-ws-check")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		ID          string `yaml:"id"`
		Credentials []struct {
			Stable bool `yaml:"stable_placeholder"`
		} `yaml:"credentials"`
		Endpoints []endpoint `yaml:"endpoints"`
	}
	if err := yaml.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if f.ID != "custos-ws-check" || len(f.Credentials) != 1 || !f.Credentials[0].Stable ||
		len(f.Endpoints) != 1 || f.Endpoints[0].Host != "custos-gw.test" || f.Endpoints[0].Port != 18443 {
		t.Errorf("profile:\n%s", b)
	}
}
