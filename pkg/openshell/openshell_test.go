package openshell

import "testing"

// A URL's endpoint is the scheme's port unless it names one, and a
// loopback host is the sandbox host's.
func TestEndpointOf(t *testing.T) {
	for raw, want := range map[string]Endpoint{
		"https://gw.example.com/mcp":   {"gw.example.com", 443},
		"http://models.example.com/v1": {"models.example.com", 80},
		"https://gw.example.com:8443/": {"gw.example.com", 8443},
		"http://localhost:8008/v1":     {HostAlias, 8008},
		"http://127.0.0.1:8008":        {HostAlias, 8008},
		"https://[::1]:9443/mcp":       {HostAlias, 9443},
	} {
		if got, err := EndpointOf(raw); err != nil || got != want {
			t.Errorf("%s: %v %v, want %v", raw, got, err, want)
		}
	}
	// A port 0 is none: a rule on it may be a rule on every port.
	for _, raw := range []string{"", "gw.example.com", "https://gw.example.com:port/", "https://gw.example.com:0/mcp",
		"https://gw.example.com:00/", "https://gw.example.com:65536/"} {
		if _, err := EndpointOf(raw); err == nil {
			t.Errorf("%q: no error", raw)
		}
	}
}
