// Package openshell turns an agent's configuration into what NVIDIA
// OpenShell needs to run it (CONTRACT.md §3a, §16a): the sandbox policy,
// the provider profile for mcp-gateway's token, and the arguments of
// `openshell sandbox create`. The policy and the profile are
// pkg/openshell's, from the agent's Sandbox (FromConfig); this package
// adds what reads agent.yaml and what runs the sandbox.
//
// The agent may reach two places: mcp-gateway's HTTPS listener (with the
// token the supervisor adds) and its model endpoint. Everything else is
// denied by OpenShell's default. Services on the host are reached as
// host.openshell.internal.
package openshell

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/url"

	"gopkg.in/yaml.v3"

	"github.com/sdrahn/custos/internal/config"
	osh "github.com/sdrahn/custos/pkg/openshell"
)

// HostImage is the image name of a sandbox on the OpenShell systemd
// compute driver, which has no image: the host's file system and its
// agent-launcher, at the same paths as in the image.
const HostImage = "host"

// Paths inside the sandbox image (packaging/openshell/Containerfile).
const (
	Launcher  = osh.Launcher
	Workdir   = "/sandbox"
	StateDir  = "/sandbox/state"
	TokenEnv  = osh.TokenEnv
	SecretEnv = "CUSTOS_RELAY_SECRET"
	ConfigEnv = "CUSTOS_CONFIG"
)

// Port is the agent's control API port: inside the sandbox (loopback)
// and on the host, where `openshell forward` makes it reachable to the
// relay. Stable per name, in 47000–47999.
func Port(agent string) int {
	h := uint32(2166136261)
	for i := 0; i < len(agent); i++ {
		h = (h ^ uint32(agent[i])) * 16777619
	}
	return 47000 + int(h%1000)
}

// HostAlias is the name a sandbox reaches the host by.
const HostAlias = osh.HostAlias

// Names of an agent's OpenShell objects.
func SandboxName(agent string) string  { return config.OpenShellSandbox(agent) }
func ProviderName(agent string) string { return "agent-" + agent + "-gateway" }
func ProfileID(agent string) string    { return osh.ProfileID(agent) }

// Policy is the agent's sandbox policy (OpenShell policy schema v1):
// FromConfig, then Sandbox.Policy.
func Policy(cfg *config.Config) ([]byte, error) {
	if _, err := osh.EndpointOf(cfg.Gateway.URL); err != nil {
		return nil, fmt.Errorf("gateway.url: %w", err)
	}
	s, err := FromConfig(cfg)
	if err != nil {
		return nil, err
	}
	return s.Policy()
}

// Profile is the agent's provider profile, which binds the gateway token
// to the gateway's endpoint only (Sandbox.Profile).
func Profile(cfg *config.Config) ([]byte, error) {
	return sandboxOf(cfg).Profile()
}

// Refresh is the gateway token's refresh metadata when the agent has an
// OAuth client (gateway.oauth): OpenShell's gateway mints its access
// tokens with the client credentials grant and renews them before they
// expire, and the sandbox's placeholder resolves to the current one, so
// the agent keeps running across renewals (CONTRACT.md §16a). The token
// endpoint is the profile's; the client id and secret are the provider's
// refresh material (agent-admin set-credential NAME gateway-client-secret).
func Refresh(cfg *config.Config) map[string]any {
	return sandboxOf(cfg).RefreshMetadata()
}

// SandboxConfig is the agent's configuration as the sandbox gets it: the
// instruction inline, the gateway by URL with the token variable.
func SandboxConfig(cfg *config.Config) ([]byte, error) {
	c := *cfg
	c.InstructionFile = ""
	c.Gateway.Socket = ""
	c.Gateway.TokenEnv = TokenEnv
	// The token's issuer is OpenShell's business, not the agent's.
	c.Gateway.OAuth = nil
	// The host's loopback is the sandbox's host.openshell.internal.
	c.Gateway.URL = hostURL(c.Gateway.URL)
	if c.Model.Endpoint != "" {
		c.Model.Endpoint = hostURL(c.Model.Endpoint)
	}
	return yaml.Marshal(&c)
}

// CreateArgs are the arguments of `openshell` that create the sandbox,
// and the environment to run it with: the relay secret and the
// configuration go into the sandbox with --env-from, from the CLI's
// environment, never on its command line, which any local user can read
// in /proc (security review H2).
func CreateArgs(cfg *config.Config, image, policyFile, secret string, port int) (args, env []string, err error) {
	sc, err := SandboxConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	return []string{
			"sandbox", "create", "--name", SandboxName(cfg.Name), "--from", image,
			"--policy", policyFile, "--provider", ProviderName(cfg.Name),
			"--env-from", SecretEnv,
			"--env-from", ConfigEnv,
			"--env", "STATE_DIRECTORY=" + StateDir,
			"--detach", "--",
			Launcher, "serve", "--config-env", ConfigEnv, "--listen-tcp", fmt.Sprintf("127.0.0.1:%d", port), "--idle-exit", "0",
		}, []string{
			SecretEnv + "=" + secret,
			ConfigEnv + "=" + base64.StdEncoding.EncodeToString(sc),
		}, nil
}

// hostURL replaces a loopback host by the sandbox's name for the host.
func hostURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	h := u.Hostname()
	if h == "localhost" || (net.ParseIP(h) != nil && net.ParseIP(h).IsLoopback()) {
		if p := u.Port(); p != "" {
			u.Host = net.JoinHostPort(HostAlias, p)
		} else {
			u.Host = HostAlias
		}
	}
	return u.String()
}
