package admin

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sdrahn/custos/internal/host"
	"github.com/sdrahn/custos/internal/journal"
)

// The tests of the fixes after the security review of 1.0.

func created(t *testing.T, a *Admin, name, y string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "a.yaml")
	os.WriteFile(f, []byte(y), 0o644)
	if err := a.Create(name, f); err != nil {
		t.Fatal(err)
	}
}

// A change of an agent's data that cannot have its lock within the wait
// is an error, and writes nothing (R1).
func TestNoWriteWithoutTheLock(t *testing.T) {
	a, _ := newAdmin(t)
	created(t, a, "patch-pilot", yml)
	unlock, err := a.Lock("agent-patch-pilot")
	if err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { host.LockWait = d }(host.LockWait)
	host.LockWait = 50 * time.Millisecond
	before, _ := os.ReadFile(a.GatewayFile("patch-pilot"))
	for what, do := range map[string]func() error{
		"mode":        func() error { return a.SetMode("patch-pilot", "bounded") },
		"pause":       func() error { return a.Pause("patch-pilot", "alice", true) },
		"permissions": func() error { return a.SetPermissions("patch-pilot", strings.NewReader("- {server: zypp, tool: x}\n")) },
		"owners":      func() error { return a.SetOwners("patch-pilot", []string{"user:alice"}) },
	} {
		if err := do(); err == nil || !strings.Contains(err.Error(), "held by another agent-admin") {
			t.Errorf("%s while the lock is held: %v", what, err)
		}
	}
	if after, _ := os.ReadFile(a.GatewayFile("patch-pilot")); string(after) != string(before) {
		t.Errorf("written without the lock:\n%s", after)
	}
	unlock()
	if err := a.SetMode("patch-pilot", "bounded"); err != nil {
		t.Errorf("after the lock's release: %v", err)
	}
}

// Two changes at once both hold: each reads the data under the lock.
func TestConcurrentChangesBothHold(t *testing.T) {
	a, _ := newAdmin(t)
	a.Control = func(string, string) error { return nil }
	created(t, a, "patch-pilot", yml)
	// One change stops between its read and its write until the other
	// has asked for the lock.
	asked := make(chan struct{})
	done := make(chan error, 1)
	err := a.UpdateGateway("patch-pilot", func(d *GatewayData) (bool, error) {
		go func() {
			close(asked)
			done <- a.UpdateGateway("patch-pilot", func(d *GatewayData) (bool, error) {
				d.Paused = true
				return true, nil
			})
		}()
		<-asked
		time.Sleep(50 * time.Millisecond)
		d.Mode = "bounded"
		return false, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if d, _ := a.ReadGateway("patch-pilot"); d.Mode != "bounded" || !d.Paused {
		t.Errorf("one change took the other back: %+v", d)
	}
}

// Root's records of a pause and a resume (R8): the agent's own
// agent.paused is not all there is.
func TestPauseAndResumeAreRecorded(t *testing.T) {
	a, r := newAdmin(t)
	created(t, a, "patch-pilot", yml)
	if err := a.Pause("patch-pilot", "alice", true); err != nil {
		t.Fatal(err)
	}
	if e := r.Journal.Events(journal.PauseSet); len(e) != 1 || e[0].Fields["BY"] != "alice" {
		t.Errorf("pause.set: %v", r.Journal.Records)
	}
	if e := r.Journal.Events(journal.PauseCleared); len(e) != 0 {
		t.Errorf("pause.cleared after a pause: %v", e)
	}
	if err := a.Pause("patch-pilot", "bob", false); err != nil {
		t.Fatal(err)
	}
	if e := r.Journal.Events(journal.PauseCleared); len(e) != 1 || e[0].Fields["BY"] != "bob" {
		t.Errorf("pause.cleared: %v", r.Journal.Records)
	}
	// A pause that was not written is not recorded.
	os.Remove(a.GatewayFile("patch-pilot"))
	os.Mkdir(a.GatewayFile("patch-pilot"), 0o755)
	if err := a.Pause("patch-pilot", "alice", true); err == nil {
		t.Error("a pause with unreadable data")
	}
	if e := r.Journal.Events(journal.PauseSet); len(e) != 1 {
		t.Errorf("a failed pause was recorded: %v", e)
	}
}

// stop-all names a sandbox it could not stop, and fails (R4).
func TestStopAllReportsASandboxItCouldNotStop(t *testing.T) {
	a, r := newAdmin(t)
	created(t, a, "sb", oshYml)
	created(t, a, "patch-pilot", yml)
	r.Fail = func(c string) bool { return strings.Contains(c, "sandbox stop agent-sb") }
	// OpenShell says the sandbox still runs.
	a.Output = func(_ io.Reader, name string, args ...string) ([]byte, error) {
		if c := name + " " + strings.Join(args, " "); c != "openshell -g openshell sandbox get agent-sb -o json" {
			t.Errorf("asked %q", c)
		}
		return []byte(`{"name": "agent-sb", "phase": "Ready"}`), nil
	}
	err := a.StopAll("alice")
	if err == nil || !testHas(err.Error(), "may still run", "sandbox agent-sb", `"Ready"`) {
		t.Errorf("stop-all with a sandbox that did not stop: %v", err)
	}
	if b, _ := os.ReadFile(a.Path(GatewayStop)); !strings.Contains(string(b), "stopped: true") {
		t.Errorf("the flag: %s", b)
	}
	// A sandbox OpenShell refuses to stop because it is stopped: no error.
	a.Output = func(io.Reader, string, ...string) ([]byte, error) {
		return []byte(`{"phase": "Stopped", "provisioning": {"phase": "ready"}}`), nil
	}
	if err := a.StopAll("alice"); err != nil {
		t.Errorf("stop-all with a stopped sandbox: %v", err)
	}
	// OpenShell does not answer: an error for an agent that has a
	// sandbox (its socket is enabled), none for one that never had one.
	a.Output = func(io.Reader, string, ...string) ([]byte, error) { return nil, errors.New("unreachable") }
	if err := a.StopAll("alice"); err != nil {
		t.Errorf("stop-all, an agent without a sandbox yet: %v", err)
	}
	r.Gone = func(c string) error {
		if c == "systemctl is-enabled --quiet agent-openshell@sb.socket" {
			return nil
		}
		return errors.New("no")
	}
	if err := a.StopAll("alice"); err == nil || !testHas(err.Error(), "sandbox agent-sb", "does not say how it is") {
		t.Errorf("stop-all, OpenShell not answering: %v", err)
	}
}

// An OpenShell agent whose agent.yaml does not load, or is gone, is
// still stopped with its sandbox: openshell.env says what it is (R4).
func TestStopAllStopsAnAgentWithABrokenConfiguration(t *testing.T) {
	a, r := newAdmin(t)
	created(t, a, "sb", oshYml)
	created(t, a, "gone", strings.Replace(oshYml, "name: sb", "name: gone", 1))
	os.WriteFile(filepath.Join(a.AgentDir("sb"), "agent.yaml"), []byte("version: 1\nname: [broken\n"), 0o640)
	os.Remove(filepath.Join(a.AgentDir("gone"), "agent.yaml"))
	r.Cmds = nil
	if err := a.StopAll("alice"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"openshell -g openshell sandbox stop agent-sb", "openshell -g openshell sandbox stop agent-gone"} {
		if !slices.Contains(r.Cmds, want) {
			t.Errorf("stop-all did not run %q:\n%s", want, strings.Join(r.Cmds, "\n"))
		}
	}
	// And one that fails there is named.
	r.Fail = func(c string) bool { return strings.Contains(c, "sandbox stop agent-sb") }
	a.Output = func(io.Reader, string, ...string) ([]byte, error) { return []byte(`{"phase":"Ready"}`), nil }
	if err := a.StopAll("alice"); err == nil || !strings.Contains(err.Error(), "sandbox agent-sb") {
		t.Errorf("stop-all: %v", err)
	}
}

// The stop's flag, as the units ask for it (agent-admin stopped): what
// cannot be read or does not say is an error, never "not stopped" (R4).
func TestStopped(t *testing.T) {
	a, _ := newAdmin(t)
	if _, err := a.Stopped(); err == nil {
		t.Error("no flag file: not an error")
	}
	if err := a.StopAll("alice"); err != nil {
		t.Fatal(err)
	}
	if c, err := a.Stopped(); err != nil || !c.Stopped || c.By != "alice" {
		t.Errorf("after stop-all: %+v %v", c, err)
	}
	if err := a.ReleaseAll("bob"); err != nil {
		t.Fatal(err)
	}
	if c, err := a.Stopped(); err != nil || c.Stopped {
		t.Errorf("after release-all: %+v %v", c, err)
	}
	for _, bad := range []string{"", "_control: {}\n", "_control: {stopped: maybe}\n", "_control: [\n", "other: {stopped: false}\n"} {
		os.WriteFile(a.Path(GatewayStop), []byte(bad), 0o644)
		if c, err := a.Stopped(); err == nil {
			t.Errorf("flag %q: %+v, want an error", bad, c)
		}
	}
}

// release-all forgets the failures of the units it starts: a socket
// someone connected to during the stop hit its service's start limit.
func TestReleaseAllResetsFailedUnits(t *testing.T) {
	a, r := newAdmin(t)
	created(t, a, "patch-pilot", yml)
	r.Gone = func(c string) error {
		if c == "systemctl is-enabled --quiet agent@patch-pilot.socket" {
			return nil
		}
		return errors.New("disabled")
	}
	r.Cmds = nil
	if err := a.ReleaseAll("bob"); err != nil {
		t.Fatal(err)
	}
	if w := inOrder(r.Cmds, "systemctl reset-failed agent@patch-pilot.socket agent@patch-pilot.service", "systemctl start agent@patch-pilot.socket"); w != "" {
		t.Errorf("release-all: missing %q in\n%s", w, strings.Join(r.Cmds, "\n"))
	}
}

// "clients" is no agent's name: its account would be agent-clients, the
// supervisors' group; and no agent takes over an account that is there
// and not an agent's (R5).
func TestCreateRefusesAnAccountThatIsNotAnAgents(t *testing.T) {
	a, r := newAdmin(t)
	f := filepath.Join(t.TempDir(), "a.yaml")
	os.WriteFile(f, []byte(strings.Replace(yml, "patch-pilot", "clients", 1)), 0o644)
	err := a.Create("clients", f)
	if err == nil || !testHas(err.Error(), `"clients" is not a name for an agent`, "agent-clients") {
		t.Errorf("create clients: %v", err)
	}
	if err := a.Check(f); err == nil || !strings.Contains(err.Error(), "not a name for an agent") {
		t.Errorf("check of a file for clients: %v", err)
	}
	if len(r.Cmds) != 0 {
		t.Errorf("commands for a refused name: %v", r.Cmds)
	}
	if _, err := os.Stat(a.Path("/etc/sysusers.d/agent-clients.conf")); err == nil {
		t.Error("a sysusers file for agent-clients")
	}
	os.MkdirAll(a.Path("/etc"), 0o755)
	os.WriteFile(a.Path("/etc/passwd"), []byte("root:x:0:0::/root:/bin/sh\nagent-web:x:1001:1001::/home/agent-web:/bin/sh\n"), 0o644)
	os.WriteFile(a.Path("/etc/group"), []byte("root:x:0:\nagent-ops:x:1002:alice,bob\nagent-patch-pilot-admins:x:1003:\n"), 0o644)
	for _, name := range []string{"web", "ops"} {
		os.WriteFile(f, []byte(strings.Replace(yml, "patch-pilot", name, 1)), 0o644)
		if err := a.Create(name, f); err == nil || !testHas(err.Error(), "agent-"+name+" exists that agent-admin did not create") {
			t.Errorf("create %s: %v", name, err)
		}
		if _, err := os.Stat(a.AgentDir(name)); err == nil {
			t.Errorf("agent %s was created", name)
		}
	}
	// An account agent-admin made before (the agent was deleted; its
	// user stays) is the agent's again; another name's is not in the way.
	os.WriteFile(f, []byte(yml), 0o644)
	if err := a.Create("patch-pilot", f); err != nil {
		t.Fatal(err)
	}
	if err := a.Delete("patch-pilot", false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(a.Path("/etc/passwd"), []byte("agent-patch-pilot:x:990:990::/var/lib/agents/patch-pilot:/usr/sbin/nologin\n"), 0o644)
	if err := a.Create("patch-pilot", f); err != nil {
		t.Errorf("create again after delete: %v", err)
	}
}

// The fence sets the whole list each start: reset, what the unit's
// files allow, this start's addresses. An earlier start's addresses go,
// also when this start has none or the lookup fails (R6).
func TestFenceReplacesEarlierAddresses(t *testing.T) {
	a, r := newAdmin(t)
	created(t, a, "patch-pilot", strings.Replace(yml, "http://ai:8000/v1", "https://ai.example.com/v1", 1))
	const set = "systemctl set-property --runtime agent@patch-pilot.service IPAddressAllow= IPAddressAllow=localhost"
	fence := func() (string, error) {
		r.Cmds = nil
		err := a.Fence("patch-pilot")
		if len(r.Cmds) != 1 {
			t.Fatalf("commands %v", r.Cmds)
		}
		return r.Cmds[0], err
	}
	a.LookupHost = func(string) ([]string, error) { return []string{"10.0.5.20", "10.0.5.21"}, nil }
	if c, err := fence(); err != nil || c != set+" IPAddressAllow=10.0.5.20 IPAddressAllow=10.0.5.21" {
		t.Errorf("addresses: %q %v", c, err)
	}
	// The lookup fails: reset to the unit's own, and the error.
	a.LookupHost = func(string) ([]string, error) { return nil, errors.New("no such host") }
	if c, err := fence(); err == nil || !strings.Contains(err.Error(), "it reaches only this host") || c != set {
		t.Errorf("a failed lookup: %q %v", c, err)
	}
	// No addresses (a model on this host): reset to the unit's own.
	os.WriteFile(filepath.Join(a.AgentDir("patch-pilot"), "agent.yaml"), []byte(strings.Replace(yml, "http://ai:8000/v1", "http://127.0.0.1:8000/v1", 1)), 0o640)
	if c, err := fence(); err != nil || c != set {
		t.Errorf("no addresses: %q %v", c, err)
	}
	// What an administrator's drop-in allows stays, as systemd reads it;
	// what set-property wrote before (the control directory) does not.
	w := func(path, body string) {
		os.MkdirAll(filepath.Dir(a.Path(path)), 0o755)
		os.WriteFile(a.Path(path), []byte(body), 0o644)
	}
	w("/usr/lib/systemd/system/agent@.service", "[Service]\nIPAddressDeny=any\nIPAddressAllow=localhost\n")
	w("/etc/systemd/system/agent@patch-pilot.service.d/override.conf", "[Service]\n# a proxy\nIPAddressAllow=10.0.9.0/24 fd00:9::/64\nIPAddressAllow=bad;value\n")
	w("/etc/systemd/system/agent@.service.d/10-all.conf", "[Service]\nIPAddressAllow=10.0.8.1\n")
	w("/usr/lib/systemd/system/agent@.service.d/10-all.conf", "[Service]\nIPAddressAllow=10.0.7.7\n")
	w("/run/systemd/system.control/agent@patch-pilot.service.d/50-IPAddressAllow.conf", "[Service]\nIPAddressAllow=\nIPAddressAllow=203.0.113.5\n")
	if c, err := fence(); err != nil || c != set+" IPAddressAllow=10.0.8.1 IPAddressAllow=10.0.9.0/24 IPAddressAllow=fd00:9::/64" {
		t.Errorf("with drop-ins: %q %v", c, err)
	}
	// A drop-in that resets the list takes localhost, too.
	w("/etc/systemd/system/agent@patch-pilot.service.d/00-reset.conf", "[Service]\nIPAddressAllow=\n")
	w("/etc/systemd/system/agent@.service.d/10-all.conf", "[Service]\n")
	if c, _ := fence(); c != "systemctl set-property --runtime agent@patch-pilot.service IPAddressAllow= IPAddressAllow=10.0.9.0/24 IPAddressAllow=fd00:9::/64" {
		t.Errorf("with a reset: %q", c)
	}
}

// delete of an OpenShell agent whose agent.yaml does not load: still an
// OpenShell agent (openshell.env), with its relay's units, sandbox and
// provider (R8).
func TestDeleteOpenShellAgentWithABrokenConfiguration(t *testing.T) {
	a, r := newAdmin(t)
	created(t, a, "sb", oshYml)
	if err := a.SetCredential("sb", "gateway-token", strings.NewReader("tok\n")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(a.AgentDir("sb"), "agent.yaml"), []byte("version: 1\nname: [broken\n"), 0o640)
	r.Cmds = nil
	if err := a.Delete("sb", false); err != nil {
		t.Fatal(err)
	}
	if w := inOrder(r.Cmds, "systemctl disable --now agent-openshell@sb.socket agent-openshell@sb.service",
		"openshell -g openshell sandbox delete agent-sb", "openshell -g openshell sandbox get agent-sb",
		"openshell -g openshell provider delete agent-sb-gateway", "openshell -g openshell profile delete custos-gateway-sb"); w != "" {
		t.Errorf("delete: missing %q in\n%s", w, strings.Join(r.Cmds, "\n"))
	}
	if _, err := os.Stat(a.AgentDir("sb")); err == nil {
		t.Error("the agent's directory is still there")
	}
}

// What OpenShell did not delete is an error that names it; the agent is
// removed from the host all the same.
func TestDeleteReportsWhatOpenShellKept(t *testing.T) {
	a, r := newAdmin(t)
	created(t, a, "sb", oshYml)
	if err := a.SetCredential("sb", "gateway-token", strings.NewReader("tok\n")); err != nil {
		t.Fatal(err)
	}
	// The sandbox was made (its socket is enabled); OpenShell refuses.
	r.Gone = func(c string) error {
		if strings.Contains(c, "is-enabled --quiet agent-openshell@sb.socket") {
			return nil
		}
		return errors.New("not found")
	}
	r.Fail = func(c string) bool {
		return strings.Contains(c, "sandbox delete agent-sb") || strings.Contains(c, "provider delete agent-sb-gateway")
	}
	err := a.Delete("sb", false)
	if err == nil || !testHas(err.Error(), "removed from this host", "sandbox agent-sb", "provider agent-sb-gateway", "holds its gateway credential") {
		t.Errorf("delete with OpenShell refusing: %v", err)
	}
	if _, serr := os.Stat(a.AgentDir("sb")); serr == nil {
		t.Error("the agent's directory is still there")
	}
	// Before set-credential there is neither: a refusal is no error.
	created(t, a, "sb", oshYml)
	r.Gone = nil
	if err := a.Delete("sb", false); err != nil {
		t.Errorf("delete before set-credential: %v", err)
	}
}

// edit of a name that has no agent makes none (R8).
func TestEditRefusesWhatIsNoAgent(t *testing.T) {
	a, r := newAdmin(t)
	f := filepath.Join(t.TempDir(), "a.yaml")
	os.WriteFile(f, []byte(yml), 0o644)
	err := a.Edit("patch-pilot", f)
	if err == nil || !strings.Contains(err.Error(), "no such agent patch-pilot") {
		t.Errorf("edit without an agent: %v", err)
	}
	if _, serr := os.Stat(a.AgentDir("patch-pilot")); serr == nil {
		t.Error("edit made the agent's directory")
	}
	if names, _ := a.List(); len(names) != 0 || len(r.Cmds) != 0 {
		t.Errorf("after the refusal: %v %v", names, r.Cmds)
	}
	// An agent whose agent.yaml is broken is there, and edit repairs it.
	created(t, a, "patch-pilot", yml)
	os.WriteFile(filepath.Join(a.AgentDir("patch-pilot"), "agent.yaml"), []byte("name: [broken\n"), 0o640)
	if err := a.Edit("patch-pilot", f); err != nil {
		t.Errorf("edit of a broken agent.yaml: %v", err)
	}
}

// A pause that is written is recorded, also when the gateway's OPA does
// not load it in time and the command fails for that.
func TestPauseIsRecordedThoughThePolicyIsLate(t *testing.T) {
	a, r := newAdmin(t)
	created(t, a, "patch-pilot", yml)
	now := a.Now()
	a.Now = func() time.Time { now = now.Add(time.Second); return now }
	a.PolicyWait = time.Second
	a.OPAData = func(string) (any, error) { return nil, nil } // never loads
	if err := a.Pause("patch-pilot", "alice", true); err == nil || !strings.Contains(err.Error(), "did not load the change") {
		t.Errorf("pause with a stale gateway: %v", err)
	}
	if d, _ := a.ReadGateway("patch-pilot"); !d.Paused {
		t.Error("the pause was not written")
	}
	if e := r.Journal.Events(journal.PauseSet); len(e) != 1 {
		t.Errorf("pause.set: %v", r.Journal.Records)
	}
}
