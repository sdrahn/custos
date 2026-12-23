package openshell

import (
	"fmt"

	"github.com/sdrahn/custos/internal/config"
	osh "github.com/sdrahn/custos/pkg/openshell"
)

// FromConfig is the Sandbox of a Custos agent (CONTRACT.md §14, §16a).
func FromConfig(cfg *config.Config) (osh.Sandbox, error) {
	s := sandboxOf(cfg)
	if cfg.Model.Provider == "openai" {
		m, err := osh.EndpointOf(cfg.Model.Endpoint)
		if err != nil {
			return osh.Sandbox{}, fmt.Errorf("model.endpoint: %w", err)
		}
		s.Models = []osh.Endpoint{m}
	} else {
		s.Models = []osh.Endpoint{{Host: "generativelanguage.googleapis.com", Port: 443}, {Host: "*-aiplatform.googleapis.com", Port: 443}}
	}
	return s, nil
}

// sandboxOf is FromConfig without the model endpoints, which the
// provider profile does not need.
func sandboxOf(cfg *config.Config) osh.Sandbox {
	s := osh.Sandbox{Name: cfg.Name, GatewayURL: cfg.Gateway.URL, InspectModels: cfg.Sandbox.OpenShellInspectModel}
	if o := cfg.Gateway.OAuth; o != nil {
		s.Refresh = &osh.TokenRefresh{TokenURL: o.TokenURL, Scopes: o.Scopes, RefreshBefore: o.RefreshBefore}
	}
	return s
}
