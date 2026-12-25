package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const sample = `
version: 1
name: patch-pilot
model: {provider: openai, name: qwen3-32b, endpoint: "https://ai.example/v1"}
instruction: "Keep the host patched."
gateway: {servers: [zypp, systemd], tools: [zypp__list_updates]}
interaction: {agui: true, client_tools: {allow: [confirm_window]}}
`

func TestParse(t *testing.T) {
	c, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if c.Gateway.Socket != GatewaySocket || c.Limits.MaxToolCalls != 40 || c.Sessions.RetentionDays != 30 {
		t.Errorf("defaults not applied: %+v", c)
	}
	if !c.Interaction.ClientTools.Allowed("confirm_window") || c.Interaction.ClientTools.Allowed("x") {
		t.Error("client_tools allow list")
	}
	if !c.ShowsTool("zypp__list_updates") || c.ShowsTool("zypp__install") || c.ShowsTool("fs__read") {
		t.Error("ShowsTool")
	}
	// No timeout of its own by default; one when given.
	if c.Model.Timeout() != 0 {
		t.Errorf("default timeout %s", c.Model.Timeout())
	}
	c2, err := Parse([]byte(strings.Replace(sample, `endpoint: "https://ai.example/v1"}`, `endpoint: "https://ai.example/v1", timeout_seconds: 1800, max_output_tokens: 2048, reasoning_effort: none}`, 1)))
	if err != nil || c2.Model.Timeout().Minutes() != 30 || c2.Model.MaxOutputTokens != 2048 || c2.Model.ReasoningEffort != "none" {
		t.Errorf("timeout_seconds, max_output_tokens: %v %v", c2, err)
	}
	if c.Model.MaxOutputTokens != 0 {
		t.Errorf("default max_output_tokens %d", c.Model.MaxOutputTokens)
	}
}

func TestParseErrors(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"version":          {"version: 2\nname: ab\nmodel: {provider: vertex, name: m}\ngateway: {servers: [a]}", "version: 2"},
		"name":             {"version: 1\nname: Bad\nmodel: {provider: vertex, name: m}\ngateway: {servers: [a]}", "name:"},
		"unknown key":      {"version: 1\nname: ab\nmodel: {provider: vertex, name: m}\ngateway: {servers: [a]}\nlimitz: {}", "limitz"},
		"no servers":       {"version: 1\nname: ab\nmodel: {provider: vertex, name: m}", "gateway.servers"},
		"tool server":      {"version: 1\nname: ab\nmodel: {provider: vertex, name: m}\ngateway: {servers: [a], tools: [b__x]}", `gateway.tools: "b__x": its server "b" is not in gateway.servers: add b to gateway.servers`},
		"gemini key":       {"version: 1\nname: ab\nmodel: {provider: gemini, name: m}\ngateway: {servers: [a]}", "API key"},
		"client tools":     {"version: 1\nname: ab\nmodel: {provider: vertex, name: m}\ngateway: {servers: [a]}\ninteraction: {client_tools: allow}", "client_tools"},
		"timeout":          {"version: 1\nname: ab\nmodel: {provider: vertex, name: m, timeout_seconds: -1}\ngateway: {servers: [a]}", "model.timeout_seconds: -1"},
		"max output":       {"version: 1\nname: ab\nmodel: {provider: vertex, name: m, max_output_tokens: -1}\ngateway: {servers: [a]}", "model.max_output_tokens: -1"},
		"reasoning":        {"version: 1\nname: ab\nmodel: {provider: openai, name: m, endpoint: \"http://x\", reasoning_effort: off}\ngateway: {servers: [a]}", "model.reasoning_effort: \"off\""},
		"reasoning gemini": {"version: 1\nname: ab\nmodel: {provider: vertex, name: m, reasoning_effort: none}\ngateway: {servers: [a]}", "model.reasoning_effort: only for provider openai"},
	} {
		_, err := Parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "patch-pilot")
	os.Mkdir(dir, 0o755)
	y := strings.Replace(sample, `instruction: "Keep the host patched."`, "instruction_file: instruction.md", 1)
	os.WriteFile(filepath.Join(dir, "agent.yaml"), []byte(y), 0o644)
	os.WriteFile(filepath.Join(dir, "instruction.md"), []byte("Be careful."), 0o644)
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Instruction != "Be careful." {
		t.Errorf("instruction = %q", c.Instruction)
	}
	other := filepath.Join(filepath.Dir(dir), "other")
	os.Rename(dir, other)
	if _, err := Load(other); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Errorf("name/dir mismatch: %v", err)
	}
}

func TestSandbox(t *testing.T) {
	c, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if l := c.Lifecycle(); l["kind"] != "systemd" || l["service"] != "agent@patch-pilot.service" || l["socket"] != "agent@patch-pilot.socket" {
		t.Errorf("default lifecycle %v", l)
	}
	osh := strings.Replace(sample, "gateway: {servers: [zypp, systemd], tools: [zypp__list_updates]}", "gateway: {url: \"https://host.openshell.internal:8443/mcp\", token_env: AGENT_GATEWAY_TOKEN, servers: [zypp]}", 1)
	c, err = Parse([]byte(osh + "sandbox: {kind: openshell}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if l := c.Lifecycle(); l["kind"] != "openshell" || l["sandbox"] != "agent-patch-pilot" || l["gateway"] != "openshell" || l["driver"] != "container" || l["service"] != "agent-openshell@patch-pilot.service" {
		t.Errorf("openshell lifecycle %v", l)
	}
	c, err = Parse([]byte(osh + "sandbox: {kind: openshell, openshell_driver: systemd}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Sandbox.OpenShellDriver != "systemd" || c.Lifecycle()["driver"] != "systemd" {
		t.Errorf("openshell_driver systemd: %+v %v", c.Sandbox, c.Lifecycle())
	}
	for _, bad := range []string{"sandbox: {kind: docker}\n", "sandbox: {kind: systemd, openshell_gateway: x}\n",
		"sandbox: {kind: systemd, openshell_driver: systemd}\n", "sandbox: {kind: openshell, openshell_driver: podman}\n",
		"sandbox: {kind: systemd, openshell_inspect_model: true}\n"} {
		if _, err := Parse([]byte(sample + bad)); err == nil || !strings.Contains(err.Error(), "sandbox.") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestGatewayURL(t *testing.T) {
	base := "version: 1\nname: ab\nmodel: {provider: vertex, name: m}\n"
	for gw, want := range map[string]string{
		"gateway: {servers: [a], url: \"https://gw:8443/mcp\"}":                            "",
		"gateway: {servers: [a], url: \"http://127.0.0.1:8443/mcp\", token_env: GW_TOKEN}": "",
		"gateway: {servers: [a], url: \"http://gw:8443/mcp\"}":                             "want an https URL",
		"gateway: {servers: [a], url: \"https://gw/mcp\", socket: /run/x.sock}":            "not both",
		"gateway: {servers: [a], url: \"https://gw/mcp\", token_env: \"bad name\"}":        "environment variable",
		"gateway: {servers: [a], token_env: GW_TOKEN}":                                     "only with gateway.url",
		"gateway: {servers: [a]}\nsandbox: {kind: openshell}":                              "reaches the gateway over HTTPS",
	} {
		c, err := Parse([]byte(base + gw + "\n"))
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", gw, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: %v, want %q", gw, err, want)
		case want == "" && c.Gateway.Socket != "":
			t.Errorf("%s: socket defaulted along with url", gw)
		}
	}
}

func TestGatewayOAuth(t *testing.T) {
	base := "version: 1\nname: ab\nmodel: {provider: vertex, name: m}\n"
	osh := "\nsandbox: {kind: openshell}\n"
	for gw, want := range map[string]string{
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"https://idp/token\", client_id: agent-ab, scopes: [mcp]}}" + osh:                     "",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"http://127.0.0.1:1/token\", client_id: agent-ab, refresh_before_seconds: 60}}" + osh: "",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"http://idp/token\", client_id: agent-ab}}" + osh:                                     "want an https URL",
		// Plain http only to the host itself: host.openshell.internal is
		// the host only inside a sandbox, and the secret is sent from the
		// host (security review 1.0, O7).
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"http://host.openshell.internal:8080/token\", client_id: agent-ab}}" + osh:     "want an https URL",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"http://localhost:8080/token\", client_id: agent-ab}}" + osh:                   "",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"http://[::1]:8080/token\", client_id: agent-ab}}" + osh:                       "",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"https://host.openshell.internal/token\", client_id: agent-ab}}" + osh:         "",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"https://idp/token\"}}" + osh:                                                  "client_id",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"https://idp/token\", client_id: agent-ab, scopes: [\"a b\"]}}" + osh:          "scope names",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"https://idp/token\", client_id: agent-ab, refresh_before_seconds: -1}}" + osh: "0 or more",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"https://idp/token\", client_id: agent-ab, secret: x}}" + osh:                  "secret",
		"gateway: {servers: [a], url: \"https://gw/mcp\", oauth: {token_url: \"https://idp/token\", client_id: agent-ab}}\n":                                 "only with sandbox kind openshell",
	} {
		c, err := Parse([]byte(base + gw))
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", gw, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: %v, want %q", gw, err, want)
		case want == "" && (c.Gateway.OAuth == nil || c.Gateway.OAuth.ClientID != "agent-ab"):
			t.Errorf("%s: oauth %+v", gw, c.Gateway.OAuth)
		}
	}
}

// An agent's events (§14): units whose failure starts an activity, never
// Custos's own, and no template instances; a prompt or a playbook.
func TestEvents(t *testing.T) {
	c, err := Parse([]byte(sample + `events:
  - {name: web-down, on_unit_failure: [nginx.service, php-fpm.service], prompt: "{unit} failed."}
  - {name: db, on_unit_failure: [postgresql.service], playbook: service-health, min_interval_seconds: 60}
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Events) != 2 || c.Events[0].MinInterval().Seconds() != DefaultEventInterval || c.Events[1].MinInterval().Seconds() != 60 {
		t.Errorf("events %+v", c.Events)
	}
	for name, tc := range map[string]struct{ events, want string }{
		"no units":     {"[{name: e, prompt: x}]", "events[0].on_unit_failure: want 1 to 32"},
		"own unit":     {"[{name: e, prompt: x, on_unit_failure: [agent@x.service]}]", "Custos's own units"},
		"own unit 2":   {"[{name: e, prompt: x, on_unit_failure: [custos-demote.service]}]", "Custos's own units"},
		"template":     {"[{name: e, prompt: x, on_unit_failure: [getty@tty1.service]}]", "no template instance"},
		"not a unit":   {"[{name: e, prompt: x, on_unit_failure: [nginx]}]", "want a unit name"},
		"twice":        {"[{name: e, prompt: x, on_unit_failure: [a.service, a.service]}]", "twice"},
		"no prompt":    {"[{name: e, on_unit_failure: [a.service]}]", "events[0].prompt: missing"},
		"bad name":     {"[{name: E_1, prompt: x, on_unit_failure: [a.service]}]", "events[0].name"},
		"same name":    {"[{name: e, prompt: x, on_unit_failure: [a.service]}, {name: e, prompt: x, on_unit_failure: [b.service]}]", "events[1].name"},
		"interval":     {"[{name: e, prompt: x, on_unit_failure: [a.service], min_interval_seconds: -5}]", "min_interval_seconds"},
		"bad playbook": {"[{name: e, playbook: ../x, on_unit_failure: [a.service]}]", "not a playbook name"},
	} {
		_, err := Parse([]byte(sample + "events: " + tc.events + "\n"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// An OpenShell agent's name fits OpenShell's sandbox name (at most 19
// characters): its sandbox is agent-NAME up to 13 characters, NAME itself
// beyond; a systemd agent's name may be longer.
func TestOpenShellNameLength(t *testing.T) {
	osh := strings.Replace(sample, "gateway: {servers: [zypp, systemd], tools: [zypp__list_updates]}", "gateway: {url: \"https://host.openshell.internal:8443/mcp\", token_env: AGENT_GATEWAY_TOKEN, servers: [zypp]}", 1)
	named := func(y, n string) []byte {
		return []byte(regexp.MustCompile(`(?m)^name: .*$`).ReplaceAllString(y, "name: "+n))
	}
	for _, n := range []string{"thirteen-char", "triage-openshell", "nineteen-characters"} {
		c, err := Parse(append(named(osh, n), "sandbox: {kind: openshell, openshell_driver: systemd}\n"...))
		if err != nil {
			t.Errorf("%d characters: %v", len(n), err)
			continue
		}
		if got := c.Lifecycle()["sandbox"]; got != OpenShellSandbox(n) {
			t.Errorf("%s: lifecycle sandbox %q", n, got)
		}
	}
	_, err := Parse(append(named(osh, "twenty-characters-ab"), "sandbox: {kind: openshell}\n"...))
	if err == nil || !strings.Contains(err.Error(), "at most 19") {
		t.Errorf("20 characters: %v", err)
	}
	// agent-X of 14 to 19 characters would have the sandbox of agent X.
	_, err = Parse(append(named(osh, "agent-patch-pilot"), "sandbox: {kind: openshell}\n"...))
	if err == nil || !strings.Contains(err.Error(), "sandbox of agent patch-pilot") {
		t.Errorf("agent-patch-pilot: %v", err)
	}
	if _, err := Parse(append(named(osh, "agent-short"), "sandbox: {kind: openshell}\n"...)); err != nil {
		t.Errorf("agent-short (sandbox agent-agent-short): %v", err)
	}
	if _, err := Parse(named(sample, "a-systemd-agent-with-a-long-name")); err != nil {
		t.Errorf("systemd, 32 characters: %v", err)
	}
}

func TestOpenShellSandbox(t *testing.T) {
	for name, want := range map[string]string{
		"dwt-osh":             "agent-dwt-osh",
		"thirteen-char":       "agent-thirteen-char",
		"fourteen-chars":      "fourteen-chars",
		"nineteen-characters": "nineteen-characters",
	} {
		if got := OpenShellSandbox(name); got != want {
			t.Errorf("OpenShellSandbox(%s) = %s, want %s", name, got, want)
		}
	}
}

func TestCheckEventUnits(t *testing.T) {
	if err := CheckEventUnits([]string{"nginx.service", "data.mount"}); err != nil {
		t.Error(err)
	}
	for _, c := range []struct {
		units []string
		says  string
	}{
		{nil, "1 to 32"},
		{[]string{"nginx"}, "want a unit name"},
		{[]string{"getty@tty1.service"}, "no template instance"},
		{[]string{"custos-demote.service"}, "Custos's own units"},
		{[]string{"a.service", "a.service"}, "twice"},
	} {
		if err := CheckEventUnits(c.units); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%v: %v, want %q", c.units, err, c.says)
		}
	}
}

// "clients" is a valid name that no new agent gets: its account would be
// agent-clients, the supervisors' group (security review 1.0, R5).
func TestReservedName(t *testing.T) {
	if !ValidName("clients") || ReservedName("clients") == "" {
		t.Error("clients is not reserved")
	}
	for _, ok := range []string{"client", "clients-2", "my-clients", "patch-pilot"} {
		if why := ReservedName(ok); why != "" {
			t.Errorf("%s is reserved: %s", ok, why)
		}
	}
}
