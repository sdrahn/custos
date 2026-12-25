// workstation-policy prints, for the OpenShell tests
// (test/openshell/run-spike.sh), the gateway-wide policy of a developer
// workstation (pkg/openshell's Workstation, #390), made from a Custos
// agent's agent.yaml as Custos makes the agent's own sandbox policy, with:
//
//   - the gateway's endpoint as a plain rule (GatewayRule), for the
//     agent's launcher and the probe;
//   - a package index for the probe: an inspected rest rule over HTTPS,
//     GET only, as the PoC's trusted_libraries;
//   - a second model endpoint for the probe, inspected as
//     Sandbox.InspectModels renders a model endpoint (rest, enforce,
//     access full), over plain HTTP: tls skip, without which OpenShell
//     0.1.11's proxy speaks TLS to it.
//
// The agent's own model endpoint stays as Custos renders it.
//
// With --profile ID it prints instead the Workstation's provider profile
// for the gateway, under that id, with stable_placeholder, for a token set
// from outside (without sb's gateway.oauth, which OpenShell refuses with
// the field): the VM suite imports it, to see that OpenShell takes it.
//
// Usage: workstation-policy --dir /etc/custos/agents/sb --probe /sandbox/headerprobe --library HOST:PORT --model HOST:PORT
//
//	workstation-policy --dir /etc/custos/agents/sb --profile ID
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"

	"github.com/sdrahn/custos/internal/config"
	"github.com/sdrahn/custos/internal/openshell"
	osh "github.com/sdrahn/custos/pkg/openshell"
)

func main() {
	dir := flag.String("dir", "", "the agent's configuration directory")
	probe := flag.String("probe", "", "the probe's path in the sandbox")
	library := flag.String("library", "", "the package index's host:port (HTTPS)")
	model := flag.String("model", "", "the second model endpoint's host:port (plain HTTP)")
	profileID := flag.String("profile", "", "print the provider profile, with stable_placeholder, under this id")
	flag.Parse()
	if *dir != "" && *profileID != "" {
		b, err := profile(*dir, *profileID)
		if err != nil {
			fmt.Fprintln(os.Stderr, "workstation-policy:", err)
			os.Exit(1)
		}
		os.Stdout.Write(b)
		return
	}
	if *dir == "" || *probe == "" || *library == "" || *model == "" {
		fmt.Fprintln(os.Stderr, "usage: workstation-policy --dir DIR --probe PATH --library HOST:PORT --model HOST:PORT")
		os.Exit(2)
	}
	b, err := policy(*dir, *probe, *library, *model)
	if err != nil {
		fmt.Fprintln(os.Stderr, "workstation-policy:", err)
		os.Exit(1)
	}
	os.Stdout.Write(b)
}

func policy(dir, probe, library, model string) ([]byte, error) {
	cfg, err := config.Load(dir)
	if err != nil {
		return nil, err
	}
	s, err := openshell.FromConfig(cfg)
	if err != nil {
		return nil, err
	}
	bins := s.Binaries
	if len(bins) == 0 {
		bins = []string{openshell.Launcher}
	}
	s.Binaries = append(append([]string(nil), bins...), probe)
	lh, lp, err := hostPort(library)
	if err != nil {
		return nil, fmt.Errorf("--library: %w", err)
	}
	mh, mp, err := hostPort(model)
	if err != nil {
		return nil, fmt.Errorf("--model: %w", err)
	}
	w := osh.Workstation{
		Sandbox:     s,
		GatewayRule: true,
		Rules: []osh.Rule{
			{Name: "trusted-libraries", Binaries: []string{probe}, Endpoints: []osh.RuleEndpoint{{
				Host: lh, Port: lp, Protocol: "rest", Enforcement: "enforce", Allow: []osh.Allow{{Method: "GET", Path: "/**"}},
			}}},
			{Name: "model-inspected", Binaries: []string{probe}, Endpoints: []osh.RuleEndpoint{{
				Host: mh, Port: mp, Protocol: "rest", Enforcement: "enforce", Access: "full", TLS: "skip",
			}}},
		},
	}
	return w.Policy()
}

func profile(dir, id string) ([]byte, error) {
	cfg, err := config.Load(dir)
	if err != nil {
		return nil, err
	}
	s, err := openshell.FromConfig(cfg)
	if err != nil {
		return nil, err
	}
	s.Refresh = nil
	w := osh.Workstation{Sandbox: s, GatewayRule: true, StablePlaceholder: true, ProfileID: id,
		DisplayName: "Custos workstation check", Description: "The VM suite's check of stable_placeholder (#390)"}
	return w.Profile()
}

func hostPort(s string) (string, int, error) {
	h, p, err := net.SplitHostPort(s)
	if err != nil {
		return "", 0, err
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 {
		return "", 0, fmt.Errorf("port %q", p)
	}
	return h, n, nil
}
