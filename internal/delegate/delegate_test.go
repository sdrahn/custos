package delegate

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func serve(t *testing.T, h http.HandlerFunc) string {
	dir, _ := os.MkdirTemp("", "dlg")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "api.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return sock
}

func TestRun(t *testing.T) {
	var got map[string]any
	sock := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/activities" {
			http.NotFound(w, r)
			return
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"id":"e-1","state":"finished","summary":"done"}`))
	})
	res, err := Run(context.Background(), sock, map[string]any{"prompt": "x", "wait": true, "trace": map[string]string{"parent_agent": "a"}})
	if err != nil || res["summary"] != "done" {
		t.Fatalf("%v %v", res, err)
	}
	if got["prompt"] != "x" || got["wait"] != true || got["trace"].(map[string]any)["parent_agent"] != "a" {
		t.Errorf("request %v", got)
	}
	if err := Post(context.Background(), sock, "/v1/activities"); err != nil {
		t.Errorf("Post on a 200: %v", err)
	}
}

func TestRunErrors(t *testing.T) {
	sock := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "the agent is paused", http.StatusConflict)
	})
	if _, err := Run(context.Background(), sock, map[string]any{"prompt": "x"}); err == nil || err.Error() != "agent answered 409: the agent is paused" {
		t.Errorf("err %v", err)
	}
	if err := Post(context.Background(), sock, "/v1/pause"); err == nil {
		t.Error("409 not an error")
	}
	if _, err := Run(context.Background(), "/nonexistent/api.sock", map[string]any{}); err == nil {
		t.Error("unreachable agent not an error")
	}
}

// What the delegating agent gets: the other activity's full response
// (§4), not its 500-byte summary; the summary from an agent before the
// response was kept; the diagnosis report when there is one; and an
// error, with the reason, when the activity did not finish.
func TestAnswer(t *testing.T) {
	text := func(r *mcp.CallToolResult) map[string]any {
		var m map[string]any
		json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &m)
		return m
	}
	long := strings.Repeat("| /dev/vda2 | 98 % |\n", 200) // 4 KB, far beyond a summary
	r := answer("t1", map[string]any{"id": "e-1", "state": "finished", "summary": long[:500] + "…", "response": long,
		"report": map[string]any{"kind": "diagnosis", "summary": "/var is full."}})
	m := text(r)
	if r.IsError || m["answer"] != long || m["activity"] != "e-1" || m["agent"] != "t1" {
		t.Errorf("full response: %v %v", r.IsError, m)
	}
	if rep, _ := m["report"].(map[string]any); rep["summary"] != "/var is full." {
		t.Errorf("report %v", m["report"])
	}
	if m := text(answer("t1", map[string]any{"id": "e-2", "state": "finished", "summary": "done"})); m["answer"] != "done" || m["report"] != nil {
		t.Errorf("an older agent's summary: %v", m)
	}
	r = answer("t1", map[string]any{"id": "e-3", "state": "limit", "summary": "I stopped here.", "reason": "max_tool_calls (5)"})
	if m := text(r); !r.IsError || m["reason"] != "max_tool_calls (5)" || m["state"] != "limit" {
		t.Errorf("an unfinished activity: %v %v", r.IsError, m)
	}
}

// Delegator names the agent from what mcp-gateway says about the caller
// (MCP_GATEWAY_PRINCIPAL): the kind, and for a token its issuer, before
// the subject.
func TestDelegator(t *testing.T) {
	issuers := []string{"https://idp.example/realms/agents"}
	for _, tc := range []struct {
		principal, want string
	}{
		{`{"kind":"local","sub":"agent-health-check","uid":981}`, "health-check"},
		{`{"kind":"remote","sub":"agent-dwt-osh","iss":"https://idp.example/realms/agents"}`, "dwt-osh"},
		// Not an agent:
		{``, ""},                // a gateway before 1.17.1
		{`{"kind":"none"}`, ""}, // the discovery instance
		{`{"kind":"local","sub":"alice","uid":1000}`, ""},                                              // a person
		{`{"kind":"local","sub":"agent-x"}`, ""},                                                       // local without a uid
		{`{"kind":"remote","sub":"agent-x","iss":"https://other.example"}`, ""},                        // another issuer
		{`{"kind":"remote","sub":"agent-x","iss":"https://idp.example/realms/agents","uid":1000}`, ""}, // mapped to an account
		{`{"kind":"remote","sub":"agent-../x","iss":"https://idp.example/realms/agents"}`, ""},
		{`{"kind":"remote","sub":"agent-x"}`, ""}, // no issuer
		{`not json`, ""},
	} {
		got, err := Delegator(tc.principal, issuers)
		if got != tc.want || (tc.want == "") != (err != nil) {
			t.Errorf("%s: %q, %v; want %q", tc.principal, got, err, tc.want)
		}
	}
}

// The bridge names the delegating agent to the callee.
func TestAskNamesTheDelegator(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "callee"), 0o755)
	var got string
	sock := filepath.Join(dir, "callee", "api.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get(HeaderDelegator)
		w.Write([]byte(`{"id":"e-1","state":"finished","summary":"done"}`))
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	res := Ask(context.Background(), dir, "health-check", Args{Agent: "callee", Task: "x"})
	if res.IsError || got != "health-check" {
		t.Errorf("delegator %q, result %+v", got, res)
	}
}

// agents serves fake agents under one socket directory: each name's
// handler.
func agents(t *testing.T, hs map[string]http.HandlerFunc) string {
	dir := t.TempDir()
	for name, h := range hs {
		os.MkdirAll(filepath.Join(dir, name), 0o755)
		l, err := net.Listen("unix", filepath.Join(dir, name, "api.sock"))
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: h}
		go srv.Serve(l)
		t.Cleanup(func() { srv.Close() })
	}
	return dir
}

// A report handed over by reference (§9): the bridge reads it, for the
// delegating agent, from the agent that wrote it, and hands it over only
// from the delegating activity's chain. wait: false answers at once.
func TestAskHandsAReportOver(t *testing.T) {
	var asked []string
	var started map[string]any
	triage := func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path+" for "+r.Header.Get(HeaderDelegator))
		switch r.URL.Path {
		case "/v1/activities/e-root":
			w.Write([]byte(`{"id":"e-root","root":{"agent":"web-triage","activity":"e-root"},"state":"running","report":{"kind":"diagnosis","summary":"bad include","plan":[{"step":1,"text":"restart nginx"}]}}`))
		case "/v1/activities/e-other":
			w.Write([]byte(`{"id":"e-other","root":{"agent":"web-triage","activity":"e-other"},"report":{"kind":"diagnosis"}}`))
		case "/v1/activities/e-none":
			w.Write([]byte(`{"id":"e-none","root":{"agent":"web-triage","activity":"e-root"}}`))
		default:
			http.NotFound(w, r)
		}
	}
	fix := func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&started)
		if started["wait"] == false {
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"id":"e-fix","session":"s"}`))
			return
		}
		w.Write([]byte(`{"id":"e-fix","state":"finished","summary":"done"}`))
	}
	dir := agents(t, map[string]http.HandlerFunc{"web-triage": triage, "web-fix": fix})
	trace := map[string]string{"root_agent": "web-triage", "root_activity": "e-root", "parent_agent": "web-plan", "parent_activity": "e-plan"}
	no := false
	text := func(r *mcp.CallToolResult) string { return r.Content[0].(*mcp.TextContent).Text }

	// {}: the chain's first activity's report; wait false.
	res := Ask(context.Background(), dir, "web-plan", Args{Agent: "web-fix", Task: "Fix it.", Trace: trace, Report: &ReportRef{}, Wait: &no})
	if res.IsError || text(res) != `{"activity":"e-fix","agent":"web-fix","state":"running"}` {
		t.Fatalf("result %v %s", res.IsError, text(res))
	}
	if len(asked) != 1 || asked[0] != "GET /v1/activities/e-root for web-plan" {
		t.Errorf("asked %v", asked)
	}
	rep, _ := started["report"].(map[string]any)
	if started["wait"] != false || rep["agent"] != "web-triage" || rep["activity"] != "e-root" || rep["report"].(map[string]any)["summary"] != "bad include" {
		t.Errorf("started with %v", started)
	}
	// Waiting, as before, and no report without one asked for.
	started = nil
	res = Ask(context.Background(), dir, "web-plan", Args{Agent: "web-fix", Task: "Fix it.", Trace: trace})
	if res.IsError || started["wait"] != true || started["report"] != nil || !strings.Contains(text(res), `"answer":"done"`) {
		t.Errorf("waiting: %v %s %v", res.IsError, text(res), started)
	}

	for _, c := range []struct {
		ref   ReportRef
		trace map[string]string
		says  string
	}{
		{ReportRef{Activity: "e-other"}, trace, "not of this chain"},
		{ReportRef{Activity: "e-none"}, trace, "wrote no diagnosis report"},
		{ReportRef{Activity: "e-gone"}, trace, "none that handed work over to web-plan"},
		{ReportRef{Agent: "web-fix"}, trace, "name the activity"},
		{ReportRef{Activity: "../x"}, trace, "no activity"},
		{ReportRef{}, nil, "no trace"},
	} {
		started = nil
		res := Ask(context.Background(), dir, "web-plan", Args{Agent: "web-fix", Task: "x", Trace: c.trace, Report: &c.ref})
		if !res.IsError || !strings.Contains(text(res), c.says) || started != nil {
			t.Errorf("%+v: %v %s (started %v), want %q", c.ref, res.IsError, text(res), started, c.says)
		}
	}
}
