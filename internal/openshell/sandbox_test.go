package openshell

import (
	"bytes"
	"testing"

	"github.com/sdrahn/custos/internal/config"
	osh "github.com/sdrahn/custos/pkg/openshell"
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
		if s.Name != "pp" || s.GatewayURL != "https://gw.example.com:8443/mcp" || len(s.Models) != 1 || s.Models[0] != (osh.Endpoint{Host: HostAlias, Port: 8008}) {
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
