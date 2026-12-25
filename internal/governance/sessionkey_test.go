package governance

import (
	"context"
	"testing"
)

// What the governor keeps for a session it keeps for the user's
// session: another user's session of the same id neither gets its
// events nor takes its registration, and a registration no run took is
// gone when its caller says so.
func TestPerUserSession(t *testing.T) {
	g, _ := newGov()
	alice, cancelA := g.Subscribe("alice", "s1")
	defer cancelA()
	bob, cancelB := g.Subscribe("bob", "s1")
	defer cancelB()
	g.mu.Lock()
	g.publish(Event{Kind: EvLimitExceeded, User: "bob", Session: "s1", Invocation: "e-1"})
	g.mu.Unlock()
	select {
	case e := <-alice:
		t.Errorf("bob's event reached alice's subscription: %+v", e)
	default:
	}
	select {
	case <-bob:
	default:
		t.Error("bob's event did not reach bob")
	}

	_, dead := context.WithCancel(context.Background())
	forgetA := g.Expect("alice", "s1", Start{Origin: Origin{Kind: "chat", By: "alice"}, Cancel: dead})
	forgetR := g.Expect("root", "s1", Start{Origin: Origin{Kind: "schedule", By: "nightly"}})
	g.mu.Lock()
	n, root := len(g.expect), g.expect[sessionKey("root", "s1")]
	g.mu.Unlock()
	if n != 2 || root == nil || root.Origin.Kind != "schedule" {
		t.Fatalf("two users' registrations for sessions of one id: %d, root's %+v", n, root)
	}
	// A later registration for the same session stays when the earlier
	// request ends.
	forgetLater := g.Expect("alice", "s1", Start{Origin: Origin{Kind: "api", By: "alice"}})
	forgetA()
	g.mu.Lock()
	later := g.expect[sessionKey("alice", "s1")]
	g.mu.Unlock()
	if later == nil || later.Origin.Kind != "api" {
		t.Errorf("the earlier request's end took the later registration: %+v", later)
	}
	forgetLater()
	forgetR()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.expect) != 0 {
		t.Errorf("registrations of runs that never started are kept: %d", len(g.expect))
	}
}

// The user and the session are not joined into another pair's key
// (neither has a NUL: a user is an account's name, a session id is in a
// path or a JSON string of ADK's).
func TestSessionKey(t *testing.T) {
	if sessionKey("ab", "c") == sessionKey("a", "bc") || sessionKey("a", "") == sessionKey("", "a") {
		t.Error("the key does not separate the user from the session")
	}
}
