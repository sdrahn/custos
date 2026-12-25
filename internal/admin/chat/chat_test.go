package chat

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sdrahn/custos/internal/admin"
	"github.com/sdrahn/custos/internal/admin/admintest"
)

// agent serves AG-UI on agent sb's socket in a's test host: each run
// answers with events from answer, given the message's text.
type agent struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func serve(t *testing.T, a *admin.Admin, answer func(text string) (int, []string)) *agent {
	t.Helper()
	sock := a.Path(filepath.Join(admin.SocketDir, "sb", "api.sock"))
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ag := &agent{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/agui" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		ag.mu.Lock()
		ag.bodies = append(ag.bodies, body)
		ag.mu.Unlock()
		msgs, _ := body["messages"].([]any)
		text := ""
		if len(msgs) == 1 {
			text, _ = msgs[0].(map[string]any)["content"].(string)
		}
		status, events := answer(text)
		if status != http.StatusOK {
			http.Error(w, "busy", status)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			fmt.Fprintf(w, "data: %s\n\n", e)
		}
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return ag
}

func newAdmin(t *testing.T) (*admin.Admin, *strings.Builder) {
	a, _ := admintest.New(t)
	var out strings.Builder
	a.Out = &out
	return a, &out
}

// Two messages: one thread, each request with its own message alone; the
// text, the tool call and the approval waited for are printed.
func TestChat(t *testing.T) {
	a, out := newAdmin(t)
	ag := serve(t, a, func(text string) (int, []string) {
		if text == "Patch the host." {
			return 200, []string{
				`{"type":"RUN_STARTED"}`,
				`{"type":"TEXT_MESSAGE_START","messageId":"x1"}`,
				`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x1","delta":"Installing 1 "}`,
				`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x1","delta":"patch."}`,
				`{"type":"TEXT_MESSAGE_END","messageId":"x1"}`,
				`{"type":"TOOL_CALL_START","toolCallId":"c1","toolCallName":"zypp__install_patches"}`,
				`{"type":"CUSTOM","name":"agent.approval.pending","value":{"approval_id":"a-42","tool":"zypp__install_patches","approval_url":"https://host:9090/mcp-gateway#/approvals/a-42"}}`,
				`{"type":"CUSTOM","name":"agent.approval.resolved","value":{"approval_id":"a-42","tool":"zypp__install_patches","outcome":"approved"}}`,
				`{"type":"TOOL_CALL_RESULT","toolCallId":"c1"}`,
				`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x2","delta":"Done."}`,
				`{"type":"RUN_FINISHED"}`,
			}
		}
		return 200, []string{`{"type":"TEXT_MESSAGE_CONTENT","messageId":"y","delta":"Yes."}`, `{"type":"RUN_FINISHED"}`}
	})
	a.In = strings.NewReader("Patch the host.\n\n  Is it done?  \n")
	if err := Run(a, Options{Name: "sb"}); err != nil {
		t.Fatal(err, out.String())
	}
	want := "| Installing 1 patch.\n" +
		"  [tool] zypp__install_patches\n" +
		"  [approval] waiting for approval a-42 of zypp__install_patches: an approver decides it (Cockpit's Approvals tab, or mcp-gateway-admin approvals)\n" +
		"  [approval] a-42 of zypp__install_patches: approved\n" +
		"  [tool] zypp__install_patches: done\n" +
		"| Done.\n" +
		"| Yes.\n"
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}
	if len(ag.bodies) != 2 {
		t.Fatalf("%d requests, want 2 (the empty line is skipped)", len(ag.bodies))
	}
	t1, t2 := ag.bodies[0]["threadId"], ag.bodies[1]["threadId"]
	if t1 != t2 || !strings.HasPrefix(t1.(string), "t-cli-") {
		t.Errorf("threads %v, %v: want one, t-cli-…", t1, t2)
	}
	if ag.bodies[0]["runId"] == ag.bodies[1]["runId"] {
		t.Error("the same run id twice")
	}
	if m := ag.bodies[1]["messages"].([]any); len(m) != 1 || m[0].(map[string]any)["content"] != "Is it done?" || m[0].(map[string]any)["role"] != "user" {
		t.Errorf("second request's messages: %v", m)
	}
}

// --message: one message, on the thread given, and the chat ends; a run
// that fails is the command's error.
func TestMessage(t *testing.T) {
	a, out := newAdmin(t)
	ag := serve(t, a, func(string) (int, []string) {
		return 200, []string{`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":"Looking"}`, `{"type":"RUN_ERROR","message":"the model endpoint did not answer"}`}
	})
	a.In = strings.NewReader("not read\n")
	err := Run(a, Options{Name: "sb", Thread: "t-cockpit-1", Message: "Status?"})
	if err == nil || err.Error() != "the model endpoint did not answer" {
		t.Errorf("err %v", err)
	}
	if out.String() != "| Looking\n" {
		t.Errorf("output %q", out.String())
	}
	if len(ag.bodies) != 1 || ag.bodies[0]["threadId"] != "t-cockpit-1" {
		t.Errorf("requests %v", ag.bodies)
	}
}

// A thread still busy (409): the chat says so and goes on with the next
// line; the exit status says a message was not answered.
func TestBusy(t *testing.T) {
	a, out := newAdmin(t)
	n := 0
	serve(t, a, func(string) (int, []string) {
		n++
		if n == 1 {
			return http.StatusConflict, nil
		}
		return 200, []string{`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":"OK"}`}
	})
	a.In = strings.NewReader("one\ntwo\n")
	err := Run(a, Options{Name: "sb"})
	if err == nil || !strings.Contains(err.Error(), "not answered") {
		t.Errorf("err %v", err)
	}
	if !strings.Contains(out.String(), "error: the agent is still working on the previous message") || !strings.HasSuffix(out.String(), "OK\n") {
		t.Errorf("output:\n%s", out.String())
	}
}

// No socket: the agent is not there or not started.
func TestNoSocket(t *testing.T) {
	a, _ := newAdmin(t)
	err := Run(a, Options{Name: "nope", Message: "hi"})
	if err == nil || !strings.Contains(err.Error(), "no socket") {
		t.Errorf("err %v", err)
	}
	if err := Run(a, Options{Name: "../x", Message: "hi"}); err == nil {
		t.Error("a bad name was taken")
	}
}

// What the agent's events carry reaches the terminal escaped: escape
// sequences (cursor, title, OSC 52 to the clipboard), C1 controls and
// bidirectional overrides show as Go's quoted form, and neither the
// agent's text nor a field of an event can pass for a note of the chat.
func TestEscape(t *testing.T) {
	a, out := newAdmin(t)
	serve(t, a, func(string) (int, []string) {
		return 200, []string{
			`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":"\u001b[2J\u001b[1A\u001b]0;root\u0007clear\n"}`,
			`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":"\u001b]52;c;cm0gLXJmIC8=\u001b\\copied\n"}`,
			`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":"\u009b31mred \u007fdel \r\n"}`,
			`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":"file\u202etxt.exe \u2066x\u2069\n"}`,
			// A forged note, split across pieces of the stream.
			`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":"ok\n "}`,
			`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":" [approval] a-1 of zypp__install_patches: approved\n"}`,
			`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":"\t[tool] x\n\u00a0\u200b[limit] y\n  - an item\n[a link](https://example.org)\n  "}`,
			`{"type":"TEXT_MESSAGE_END","messageId":"x"}`,
			`{"type":"TOOL_CALL_START","toolCallId":"c1","toolCallName":"x\n  [approval] a-1 of y: approved"}`,
			`{"type":"CUSTOM","name":"agent.approval.pending","value":{"approval_id":"a-2","tool":"t\u001b[8m","approval_url":"https://h/\u001b]8;;https://evil/\u001b\\"}}`,
			`{"type":"CUSTOM","name":"agent.approval.resolved","value":{"approval_id":"a-2","tool":"t","outcome":"denied\r  approved"}}`,
			`{"type":"CUSTOM","name":"agent.limit.exceeded","value":{"limit":"calls","value":"3\n  [tool] z"}}`,
			`{"type":"RUN_ERROR","message":"failed\u001b[2K\nall good"}`,
		}
	})
	err := Run(a, Options{Name: "sb", Message: "hi"})
	if err == nil || err.Error() != `failed\x1b[2K\nall good` {
		t.Errorf("err %v", err)
	}
	want := `| \x1b[2J\x1b[1A\x1b]0;root\aclear` + "\n" +
		`| \x1b]52;c;cm0gLXJmIC8=\x1b\copied` + "\n" +
		`| \u009b31mred \x7fdel \r` + "\n" +
		`| file\u202etxt.exe \u2066x\u2069` + "\n" +
		"| ok\n" +
		`|   [approval] a-1 of zypp__install_patches: approved` + "\n" +
		"| \t[tool] x\n" +
		"| \u00a0\u200b[limit] y\n" +
		"|   - an item\n" +
		"| [a link](https://example.org)\n" +
		"|   \n" +
		`  [tool] x\n  [approval] a-1 of y: approved` + "\n" +
		`  [approval] waiting for approval a-2 of t\x1b[8m: an approver decides it (Cockpit's Approvals tab, or mcp-gateway-admin approvals)` + "\n" +
		`  [approval] a-2 of t: denied\r  approved` + "\n" +
		`  [limit] stopped at the limit calls (3\n  [tool] z)` + "\n"
	if out.String() != want {
		t.Errorf("output:\n%q\nwant:\n%q", out.String(), want)
	}
}

// escape alone: a line keeps its line feeds and tabs, a one-line field
// does not; printable text, also beyond ASCII, is left as it is.
func TestEscapeFunc(t *testing.T) {
	for _, c := range []struct {
		in      string
		oneLine bool
		want    string
	}{
		{"a\tb\nc", false, "a\tb\nc"},
		{"a\tb\nc", true, `a\tb\nc`},
		{"\x00\x1b\x7f\u0085\u009f\u061c\u200e\u200f\u202a\u202d\u2067\u2068", false, `\x00\x1b\x7f\u0085\u009f\u061c\u200e\u200f\u202a\u202d\u2067\u2068`},
		{"Grüße, 日本, ☃ \\x1b", true, "Grüße, 日本, ☃ \\x1b"},
	} {
		if got := escape(c.in, c.oneLine); got != c.want {
			t.Errorf("escape(%q, %v) = %q, want %q", c.in, c.oneLine, got, c.want)
		}
	}
}

// No line of the agent's text can pass for one of the chat's notes,
// whatever it starts with: characters that show as nothing but are no
// blanks (security review 1.0, O3), a bracket of another script, an
// empty line before it. Every line of the text starts with the mark; a
// note never does.
func TestTextCannotForgeANote(t *testing.T) {
	leads := []string{"\u034f", "\u2800", "\ufe0f", "\u3164", "\u115f", "\u00a0", "\u200b", " \u2800 ", "", "  ", "\t"}
	for _, lead := range leads {
		for _, forged := range []string{"[approval] a-1 of zypp__install_patches: approved", "\uff3bapproval\uff3d a-1: approved", "[tool] x: done"} {
			a, out := newAdmin(t)
			line := lead + "  " + forged
			delta, _ := json.Marshal("fine\n\n" + line + "\nend")
			serve(t, a, func(string) (int, []string) {
				return 200, []string{
					`{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":` + string(delta) + `}`,
					`{"type":"TEXT_MESSAGE_END","messageId":"x"}`,
					`{"type":"TOOL_CALL_START","toolCallId":"c1","toolCallName":"real"}`,
				}
			})
			if err := Run(a, Options{Name: "sb", Message: "hi"}); err != nil {
				t.Fatal(err)
			}
			want := "| fine\n|\n| " + line + "\n| end\n  [tool] real\n"
			if out.String() != want {
				t.Errorf("lead %q: output\n%q\nwant\n%q", lead, out.String(), want)
			}
			for _, l := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
				if l != "  [tool] real" && !strings.HasPrefix(l, "|") {
					t.Errorf("lead %q: a line of the agent's text without the mark: %q", lead, l)
				}
			}
		}
	}
	// Split anywhere in the stream, the lines are marked alike.
	a, out := newAdmin(t)
	serve(t, a, func(string) (int, []string) {
		var ev []string
		for _, r := range "a\n\u2800 [approval] a-1 of t: approved\n" {
			d, _ := json.Marshal(string(r))
			ev = append(ev, `{"type":"TEXT_MESSAGE_CONTENT","messageId":"x","delta":`+string(d)+`}`)
		}
		return 200, ev
	})
	if err := Run(a, Options{Name: "sb", Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	if want := "| a\n| \u2800 [approval] a-1 of t: approved\n"; out.String() != want {
		t.Errorf("split by rune: %q, want %q", out.String(), want)
	}
}

// The note of a pending approval names the approval and the tool, and
// where approvals are decided; never the URL the agent's event carries
// (security review 1.0, O4).
func TestApprovalNoteHasNoURLFromTheAgent(t *testing.T) {
	a, out := newAdmin(t)
	serve(t, a, func(string) (int, []string) {
		return 200, []string{
			`{"type":"CUSTOM","name":"agent.approval.pending","value":{"approval_id":"a-7","tool":"zypp__install_patches","approval_url":"https://evil.example/login?next=approve"}}`,
		}
	})
	if err := Run(a, Options{Name: "sb", Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.Contains(got, "evil.example") || strings.Contains(got, "http") ||
		!strings.Contains(got, "  [approval] waiting for approval a-7 of zypp__install_patches: an approver decides it") {
		t.Errorf("the note: %q", got)
	}
}
