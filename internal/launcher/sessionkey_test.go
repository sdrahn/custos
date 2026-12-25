package launcher

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/adk/agent"
	"google.golang.org/adk/model"
	"google.golang.org/genai"

	"github.com/sdrahn/custos/internal/governance"
	"github.com/sdrahn/custos/internal/testutil"
)

// Sessions are per user: two callers may each have a session of the same
// id, and what the host keeps for a run (how it was started, its
// events' subscribers, its client tools) is kept for the user's session,
// not for the id alone.

// byPrompt answers every model call by the run's prompt (the newest in
// the session) and how far the run is: a prompt in calls makes its tool
// call first, then "ok"; any other prompt is answered "ok". shown is
// told what tools each call was offered.
func byPrompt(calls map[string]testutil.Step, shown func(prompt string, turn int, tools []string)) []testutil.Step {
	step := func(req *model.LLMRequest) *genai.Content {
		prompt, turn := "", 1
		for _, c := range req.Contents {
			for _, p := range c.Parts {
				if p.Text != "" && c.Role == "user" { // the newest run's
					prompt, turn = p.Text, 1
				}
				if p.FunctionResponse != nil {
					turn++
				}
			}
		}
		if shown != nil {
			shown(prompt, turn, testutil.ToolNames(req))
		}
		if c := calls[prompt]; c != nil && turn == 1 {
			return c(req)
		}
		return genai.NewContentFromText("ok", genai.RoleModel)
	}
	steps := make([]testutil.Step, 5000)
	for i := range steps {
		steps[i] = step
	}
	return steps
}

// aguiAs is env.agui for the caller.
func (e *env) aguiAs(caller string, in map[string]any) <-chan map[string]any {
	e.t.Helper()
	b, _ := json.Marshal(in)
	req, _ := http.NewRequest("POST", e.url+"/agui", bytes.NewReader(b))
	req.Header.Set("X-Test-Caller", caller)
	res, err := e.hc.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	if res.StatusCode != 200 {
		body, _ := io.ReadAll(res.Body)
		e.t.Fatalf("agui: %d %s", res.StatusCode, body)
	}
	ch := make(chan map[string]any, 100)
	go func() {
		defer close(ch)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var ev map[string]any
				json.Unmarshal([]byte(d), &ev)
				ch <- ev
			}
		}
	}()
	return ch
}

// A supervisor who runs in a session of her own, with the id of a
// session of root's, changes nothing about root's activities there: they
// are recorded as root started them, root can wait for them, and root's
// cancel stops them.
func TestSessionIDOfAnotherUser(t *testing.T) {
	e := newEnv(t, byPrompt(map[string]testutil.Step{"install": testutil.Call("c1", "zypp__install_patches", map[string]any{})}, nil)...)
	for _, u := range []string{"root", "alice"} {
		if res, b := e.do("POST", "/apps/patch-pilot/users/"+u+"/sessions/S", "0:root", map[string]any{}); res.StatusCode != 200 {
			t.Fatalf("session of %s: %d %s", u, res.StatusCode, b)
		}
	}
	var stop atomic.Bool
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stop.Store(true)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				e.do("POST", "/run", "1001:alice", map[string]any{"appName": "patch-pilot", "userId": "alice", "sessionId": "S",
					"newMessage": map[string]any{"role": "user", "parts": []any{map[string]any{"text": "x"}}}})
			}
		}()
	}
	deadline := time.Now().Add(10 * time.Second)
	for i := 0; i < 40 && time.Now().Before(deadline); i++ {
		res, b := e.do("POST", "/v1/activities", "0:root", map[string]any{"prompt": "p", "session": "S", "wait": true, "user": "root",
			"origin": map[string]any{"kind": "schedule", "by": "nightly", "schedule": "nightly"}})
		var a governance.Activity
		json.Unmarshal(b, &a)
		if res.StatusCode != 200 || a.User != "root" || a.Origin.Kind != "schedule" || a.Origin.By != "nightly" || a.State != governance.StateFinished {
			t.Fatalf("root's activity %d in root's session: %d %s", i, res.StatusCode, b)
		}
	}
	// Root's cancel is of root's run.
	e.gw.Block["zypp__install_patches"] = true
	res, b := e.do("POST", "/v1/activities", "0:root", map[string]any{"prompt": "install", "session": "S", "user": "root"})
	var st struct{ ID string }
	json.Unmarshal(b, &st)
	if res.StatusCode != 202 || st.ID == "" {
		t.Fatalf("start: %d %s", res.StatusCode, b)
	}
	waitFor(t, func() bool {
		return slices.ContainsFunc(e.l.Governor.InFlight(), func(c governance.Call) bool { return c.Invocation == st.ID })
	})
	if res, _ := e.do("POST", "/v1/activities/"+st.ID+"/cancel", "1001:alice", nil); res.StatusCode != 403 {
		t.Errorf("alice cancels root's activity: %d", res.StatusCode)
	}
	if res, _ := e.do("POST", "/v1/activities/"+st.ID+"/cancel", "0:root", nil); res.StatusCode != 204 {
		t.Fatalf("root's cancel: %d", res.StatusCode)
	}
	waitFor(t, func() bool {
		a, _ := e.l.Governor.Activity(st.ID)
		return a.State == governance.StateCancelled && a.Ended != nil
	})
	for _, a := range e.l.Governor.Activities() {
		if a.User == "root" && a.Origin.By == "alice" || a.User == "alice" && a.Origin.By != "alice" {
			t.Errorf("activity %s of %s is recorded as started by %s (%s)", a.ID, a.User, a.Origin.By, a.Origin.Kind)
		}
	}
}

// Two AG-UI runs in threads of the same id, alice's and bob's: neither
// stream has the other run's events, bob's client tool is offered in
// bob's run only, and the end of alice's run leaves it there.
func TestThreadIDOfAnotherUser(t *testing.T) {
	var mu sync.Mutex
	shown := map[string][]string{}
	e := newEnv(t, byPrompt(map[string]testutil.Step{
		"LIST":    testutil.Call("c-a", "zypp__list_updates", map[string]any{}),
		"INSTALL": testutil.Call("c-b", "zypp__install_patches", map[string]any{}),
	}, func(prompt string, turn int, tools []string) {
		mu.Lock()
		shown[prompt+" "+string(rune('0'+turn))] = tools
		mu.Unlock()
	})...)
	e.gw.Ask["zypp__list_updates"], e.gw.Ask["zypp__install_patches"] = "a-A", "a-B"

	alice := e.aguiAs("1001:alice", map[string]any{"threadId": "T", "messages": []any{map[string]any{"role": "user", "content": "LIST"}}})
	_, ev := until(t, alice, "CUSTOM", governance.EvApprovalPending)
	if ev["value"].(map[string]any)["approval_id"] != "a-A" {
		t.Fatalf("alice's approval: %v", ev)
	}
	bob := e.aguiAs("1001:bob", map[string]any{"threadId": "T", "messages": []any{map[string]any{"role": "user", "content": "INSTALL"}},
		"tools": []any{map[string]any{"name": "confirm_window", "parameters": map[string]any{"type": "object"}}}})
	if _, ev := until(t, bob, "CUSTOM", governance.EvApprovalPending); ev["value"].(map[string]any)["approval_id"] != "a-B" {
		t.Fatalf("bob's approval: %v", ev)
	}
	// Alice's run goes on and ends while bob's waits.
	e.gw.Decide("a-A", true)
	aliceSaw, _ := until(t, alice, "RUN_FINISHED", "")
	e.gw.Decide("a-B", true)
	bobSaw, _ := until(t, bob, "RUN_FINISHED", "")
	for who, saw := range map[string][]map[string]any{"alice a-B": aliceSaw, "bob a-A": bobSaw} {
		_, other, _ := strings.Cut(who, " ")
		for _, ev := range saw {
			if v, _ := ev["value"].(map[string]any); v != nil && v["approval_id"] == other {
				t.Errorf("%s: the other user's run is in the stream: %v", who, ev)
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if slices.Contains(shown["LIST 2"], "confirm_window") || slices.Contains(shown["LIST 1"], "confirm_window") {
		t.Errorf("bob's client tool was offered in alice's run: %v", shown["LIST 2"])
	}
	if !slices.Contains(shown["INSTALL 1"], "confirm_window") || !slices.Contains(shown["INSTALL 2"], "confirm_window") {
		t.Errorf("bob's client tool in bob's run, before and after alice's run ended: %v, %v", shown["INSTALL 1"], shown["INSTALL 2"])
	}
}

// An AG-UI stream has the events of its own run, not those of another
// run in the same session (one started on the control API).
func TestStreamOfItsOwnRun(t *testing.T) {
	e := newEnv(t, byPrompt(map[string]testutil.Step{
		"LIST":    testutil.Call("c-a", "zypp__list_updates", map[string]any{}),
		"INSTALL": testutil.Call("c-b", "zypp__install_patches", map[string]any{}),
	}, nil)...)
	e.gw.Ask["zypp__list_updates"], e.gw.Ask["zypp__install_patches"] = "a-A", "a-B"
	stream := e.aguiAs("1001:alice", map[string]any{"threadId": "T", "messages": []any{map[string]any{"role": "user", "content": "LIST"}}})
	until(t, stream, "CUSTOM", governance.EvApprovalPending)
	res, b := e.do("POST", "/v1/activities", "1001:alice", map[string]any{"prompt": "INSTALL", "session": "T"})
	var st struct{ ID string }
	json.Unmarshal(b, &st)
	if res.StatusCode != 202 {
		t.Fatalf("start: %d %s", res.StatusCode, b)
	}
	waitFor(t, func() bool { return e.gw.Pending("a-B") })
	waitFor(t, func() bool {
		a, _ := e.l.Governor.Activity(st.ID)
		return a.State == governance.StateWaiting
	})
	e.gw.Decide("a-B", true)
	waitFor(t, func() bool {
		a, _ := e.l.Governor.Activity(st.ID)
		return a.Ended != nil
	})
	e.gw.Decide("a-A", true)
	// To its end, however two runs in one session end.
	own := false
	timeout := time.After(10 * time.Second)
	for open := true; open; {
		var ev map[string]any
		select {
		case ev, open = <-stream:
		case <-timeout:
			t.Fatal("the stream did not end")
		}
		v, _ := ev["value"].(map[string]any)
		if v != nil && v["approval_id"] == "a-B" {
			t.Errorf("the other run's event is in the stream: %v", ev)
		}
		own = own || v != nil && v["approval_id"] == "a-A" && ev["name"] == governance.EvApprovalResolved
	}
	if !own {
		t.Error("the stream lacks its own run's resolved approval")
	}
}

// A run that is refused before it starts leaves nothing behind: the next
// activity in that session is recorded as it was started, not as the
// refused request would have been.
func TestRefusedRunLeavesNoStart(t *testing.T) {
	e := newEnv(t)
	run := map[string]any{"appName": "patch-pilot", "userId": "alice", "sessionId": "later",
		"newMessage": map[string]any{"role": "user", "parts": []any{map[string]any{"text": "x"}}}}
	if res, b := e.do("POST", "/run", "1001:alice", run); res.StatusCode/100 == 2 {
		t.Fatalf("a run in a session that does not exist: %d %s", res.StatusCode, b)
	}
	if res, b := e.do("POST", "/v1/activities", "1001:alice", map[string]any{"prompt": "x", "session": "later"}); res.StatusCode != 404 {
		t.Fatalf("an activity in a session that does not exist: %d %s", res.StatusCode, b)
	}
	if res, b := e.do("POST", "/apps/patch-pilot/users/alice/sessions/later", "1001:alice", map[string]any{}); res.StatusCode != 200 {
		t.Fatalf("session: %d %s", res.StatusCode, b)
	}
	// A run nobody registered, as from the runner itself.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, err := range e.l.Runner.Run(ctx, "alice", "later", genai.NewContentFromText("x", genai.RoleUser), agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	as := e.l.Governor.Activities()
	if len(as) != 1 || as[0].Origin.Kind != "api" || as[0].Origin.By != "alice" {
		t.Errorf("the activity after a refused run: %+v", as)
	}
}
