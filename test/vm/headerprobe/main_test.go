package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func jwtLike() string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"ES256","typ":"JWT"}`)) + "." + enc([]byte(`{"sub":"agent-sb"}`)) + ".c2lnbmF0dXJl"
}

func TestKind(t *testing.T) {
	for v, want := range map[string]string{
		"":                                    "none",
		"  ":                                  "none",
		"openshell:resolve:env:AGENT_GATEWAY": "placeholder",
		jwtLike():                             "jwt",
		"a.b":                                 "other",
		"not.a.jwt!":                          "other",
		"secret-of-some-sort":                 "other",
	} {
		if got := Kind(v); got != want {
			t.Errorf("Kind(%q) = %s, want %s", v, got, want)
		}
	}
}

func TestAuthKind(t *testing.T) {
	for h, want := range map[string]string{
		"Bearer " + jwtLike():            "jwt",
		"bearer openshell:resolve:env:X": "placeholder",
		"Basic dXNlcjpwYXNz":             "other",
		"":                               "none",
	} {
		if got := authKind(h); got != want {
			t.Errorf("authKind(%q) = %s, want %s", h, got, want)
		}
	}
}

// The probe's request reaches the echo with the variable's value, and the
// echo records its kind only.
func TestSendServe(t *testing.T) {
	var log bytes.Buffer
	var mu sync.Mutex
	srv := httptest.NewServer(handler("test", &mu, &log))
	defer srv.Close()
	for _, c := range []struct {
		value, want string
	}{{"openshell:resolve:env:AGENT_GATEWAY_TOKEN", "placeholder"}, {jwtLike(), "jwt"}} {
		log.Reset()
		t.Setenv("PROBE_TOKEN", c.value)
		var out bytes.Buffer
		if rc := send([]string{"--url", srv.URL + "/probe/library", "--env", "PROBE_TOKEN"}, &out); rc != 0 || out.String() != "status 200\n" {
			t.Fatalf("send: %d %q", rc, out.String())
		}
		var r Record
		if err := json.Unmarshal(log.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if r.Path != "/probe/library" || r.Method != http.MethodGet || r.Authorization != c.want {
			t.Errorf("record %+v, want authorization %s", r, c.want)
		}
		if strings.Contains(log.String(), c.value) {
			t.Error("the record holds the value")
		}
	}
	t.Setenv("PROBE_TOKEN", "")
	var out bytes.Buffer
	if rc := send([]string{"--url", srv.URL, "--env", "PROBE_TOKEN"}, &out); rc != 3 {
		t.Errorf("send with an empty variable: %d, want 3", rc)
	}
}

// A token in another header is named, whatever the Authorization header
// carries.
func TestTokenElsewhere(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	r.Header.Set("Authorization", "Bearer openshell:resolve:env:X")
	r.Header.Set("X-Api-Key", jwtLike())
	rec := record("test", r)
	if rec.Authorization != "placeholder" || len(rec.TokenHeaders) != 1 || rec.TokenHeaders[0] != "X-Api-Key" {
		t.Errorf("record %+v", rec)
	}
}

// The initialize request is an MCP client's.
func TestInitialize(t *testing.T) {
	var got map[string]any
	var accept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept = r.Header.Get("Accept")
		_ = json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	var out bytes.Buffer
	if rc := send([]string{"--url", srv.URL, "--mcp-initialize"}, &out); rc != 0 {
		t.Fatalf("send: %d %q", rc, out.String())
	}
	if got["method"] != "initialize" || !strings.Contains(accept, "text/event-stream") {
		t.Errorf("request %v, Accept %q", got, accept)
	}
}

// A refusal's code, as OpenShell's proxy writes it, and nothing else.
func TestErrorCode(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		want   string
	}{
		{403, `{"error":"credential_endpoint_mismatch","detail":"credential is not authorized for this request endpoint"}`, "credential_endpoint_mismatch"},
		{401, `{"error":"invalid_token"}`, "invalid_token"},
		{200, `{"error":"credential_endpoint_mismatch"}`, ""},
		{401, `{"error":"Bearer abc.def.ghi"}`, ""},
		{403, `{"error":{"code":1}}`, ""},
		{403, `Forbidden`, ""},
		{502, ``, ""},
	} {
		if got := ErrorCode(c.status, []byte(c.body)); got != c.want {
			t.Errorf("%d %s: %q, want %q", c.status, c.body, got, c.want)
		}
	}
}

// send prints the code on the status line.
func TestSendRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"credential_endpoint_mismatch","detail":"x"}`)
	}))
	defer srv.Close()
	var out bytes.Buffer
	if rc := send([]string{"--url", srv.URL}, &out); rc != 0 || out.String() != "status 403 credential_endpoint_mismatch\n" {
		t.Errorf("rc %d, %q", rc, out.String())
	}
}
