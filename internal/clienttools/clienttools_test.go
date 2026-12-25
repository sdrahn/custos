package clienttools

import (
	"testing"

	"google.golang.org/adk/agent"
	"google.golang.org/adk/model"
)

func TestProcessRequest(t *testing.T) {
	a := &clientTool{Def{Name: "a", Parameters: map[string]any{"type": "object"}}}
	b := &clientTool{Def{Name: "b"}}
	req := &model.LLMRequest{}
	if err := a.ProcessRequest(nil, req); err != nil {
		t.Fatal(err)
	}
	if err := b.ProcessRequest(nil, req); err != nil {
		t.Fatal(err)
	}
	if n := len(req.Config.Tools); n != 1 || len(req.Config.Tools[0].FunctionDeclarations) != 2 {
		t.Errorf("declarations not packed into one tool: %+v", req.Config.Tools)
	}
	if err := a.ProcessRequest(nil, req); err == nil {
		t.Error("duplicate accepted")
	}
	if !a.IsLongRunning() || !a.ClientTool() {
		t.Error("client tools are long-running client tools")
	}
}

func TestRegistry(t *testing.T) {
	r := NewRegistry()
	offered := func(user, session string) int {
		ts, err := r.Toolset().Tools(roCtx{user: user, session: session})
		if err != nil {
			t.Fatal(err)
		}
		return len(ts)
	}
	clear := r.Set("alice", "s1", []Def{{Name: "x"}})
	if offered("alice", "s1") != 1 {
		t.Fatal("not set")
	}
	// Another user's session of the same id is another session: alice's
	// tool is not offered there, and the end of alice's run leaves what
	// bob's run offers.
	if n := offered("bob", "s1"); n != 0 {
		t.Errorf("alice's tool is offered in bob's session: %d", n)
	}
	clearBob := r.Set("bob", "s1", []Def{{Name: "y"}, {Name: "z"}})
	clear()
	if offered("alice", "s1") != 0 {
		t.Error("not cleared")
	}
	if n := offered("bob", "s1"); n != 2 {
		t.Errorf("the end of alice's run changed bob's tools: %d", n)
	}
	// A run's end does not remove what a later run of the session set.
	clearLater := r.Set("bob", "s1", []Def{{Name: "y"}})
	clearBob()
	if n := offered("bob", "s1"); n != 1 {
		t.Errorf("an earlier run's end removed the later run's tools: %d", n)
	}
	clearLater()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.defs) != 0 {
		t.Errorf("left: %d", len(r.defs))
	}
}

// roCtx is the part of ADK's context the toolset reads.
type roCtx struct {
	agent.ReadonlyContext
	user, session string
}

func (c roCtx) UserID() string    { return c.user }
func (c roCtx) SessionID() string { return c.session }
