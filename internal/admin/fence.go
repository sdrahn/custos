package admin

import (
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/sdrahn/custos/internal/config"
	"github.com/sdrahn/custos/internal/host"
)

// A systemd agent's network (CONTRACT.md §3a, security review M4): the
// gateway (its Unix socket) and the model endpoint, nothing else.
// agent@.service denies every address but the host's own
// (IPAddressDeny=any, IPAddressAllow=localhost); each start, before the
// agent runs, Fence adds what the model endpoint's host resolves to and
// the nameservers the agent resolves it with, as runtime properties of
// that start, in place of an earlier start's. Should Fence fail, the
// unit's denial stands: the agent reaches nothing but the host. More
// (agent_connect_any, a proxy) is an administrator's drop-in with
// IPAddressAllow=.

// ResolvConf is where the nameservers come from.
const ResolvConf = "/etc/resolv.conf"

// FenceAddresses are the addresses a systemd agent may reach besides
// the host's own: its model endpoint's and the nameservers.
func (a *Admin) FenceAddresses(cfg *config.Config) ([]string, error) {
	if cfg.Model.Endpoint == "" {
		return nil, nil
	}
	u, err := url.Parse(cfg.Model.Endpoint)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("model.endpoint %q: no host", cfg.Model.Endpoint)
	}
	h := u.Hostname()
	var out []string
	add := func(s string) {
		if ip := net.ParseIP(s); ip != nil && !ip.IsLoopback() && !slices.Contains(out, ip.String()) {
			out = append(out, ip.String())
		}
	}
	if ip := net.ParseIP(h); ip != nil {
		add(h)
		return out, nil
	}
	lookup := a.LookupHost
	if lookup == nil {
		lookup = net.LookupHost
	}
	// As the agent resolves it (/etc/hosts, then DNS).
	addrs, err := lookup(h)
	if err != nil {
		return nil, fmt.Errorf("model.endpoint's host %s: %w", h, err)
	}
	for _, s := range addrs {
		add(s)
	}
	if b, err := os.ReadFile(a.Path(ResolvConf)); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(strings.SplitN(l, "#", 2)[0]); len(f) >= 2 && f[0] == "nameserver" {
				add(f[1])
			}
		}
	}
	return out, nil
}

// Fence lets a systemd agent's unit reach its model endpoint, for this
// start (agent@.service's ExecStartPre).
//
// systemd adds a list assignment of set-property to what the unit
// allows already, so the addresses of earlier starts would stay allowed
// until a reboot. Each start therefore sets the whole list: an empty
// assignment, which resets it, then what the unit's files allow
// (fenceBase), then this start's addresses, in one call. Without
// addresses (a model on this host) or after a failed lookup the list is
// reset to the unit's own just the same: a failed fence leaves the
// denial, whatever an earlier start had allowed (security review 1.0,
// R6).
func (a *Admin) Fence(name string) error {
	if err := host.CheckName(name); err != nil {
		return err
	}
	cfg, err := config.Load(a.AgentDir(name))
	if err != nil {
		// As for any failure: nothing of an earlier start stays.
		a.setFence(name, nil)
		return err
	}
	if cfg.Sandbox.Kind == "openshell" {
		return nil // OpenShell fences its sandbox (§16a)
	}
	addrs, err := a.FenceAddresses(cfg)
	if err != nil {
		if serr := a.setFence(name, nil); serr != nil {
			return fmt.Errorf("agent %s: %w; and resetting what its unit allows failed: %v", name, err, serr)
		}
		return fmt.Errorf("agent %s: %w; it reaches only this host", name, err)
	}
	return a.setFence(name, addrs)
}

// setFence sets what the agent's unit allows to the unit's own
// allowances and addrs, replacing what an earlier start set.
func (a *Admin) setFence(name string, addrs []string) error {
	unit := "agent@" + name + ".service"
	args := []string{"set-property", "--runtime", unit, "IPAddressAllow="}
	for _, v := range append(a.fenceBase(name), addrs...) {
		args = append(args, "IPAddressAllow="+v)
	}
	return a.Run(nil, "systemctl", args...)
}

// unitDirs are where systemd reads unit files and their drop-ins, the
// first before the others. Not the control directories
// (/run/systemd/system.control): what set-property wrote is what Fence
// replaces.
var unitDirs = []string{"/etc/systemd/system", "/run/systemd/system", "/usr/local/lib/systemd/system", "/usr/lib/systemd/system"}

// fenceValueRE is an IPAddressAllow= value: an address, a prefix or one
// of systemd's names (localhost, link-local, multicast, any).
var fenceValueRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:/-]{0,63}$`)

// fenceBase is what the unit's own files allow, without what
// set-property added: IPAddressAllow= of agent@.service (localhost, as
// shipped) and of the drop-ins an administrator wrote (systemctl edit,
// Cockpit's 50-cockpit.conf), read as systemd reads them: the unit
// file, then the drop-ins by file name, one in an earlier directory
// replacing one of the same name in a later; an empty assignment
// resets. Without a unit file (not installed): localhost.
func (a *Admin) fenceBase(name string) []string {
	var out []string
	read := func(path string) bool {
		b, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		for _, l := range strings.Split(string(b), "\n") {
			v, ok := strings.CutPrefix(strings.TrimSpace(l), "IPAddressAllow=")
			if !ok {
				continue
			}
			if strings.TrimSpace(v) == "" {
				out = nil
			}
			for _, f := range strings.Fields(v) {
				if fenceValueRE.MatchString(f) && !slices.Contains(out, f) {
					out = append(out, f)
				}
			}
		}
		return true
	}
	found := false
	for _, unit := range []string{"agent@" + name + ".service", "agent@.service"} {
		for _, d := range unitDirs {
			if !found && read(a.Path(filepath.Join(d, unit))) {
				found = true
			}
		}
	}
	if !found {
		out = []string{"localhost"}
	}
	dropIns := map[string]string{} // file name → path
	for _, d := range unitDirs {
		for _, unit := range []string{"agent@" + name + ".service.d", "agent@.service.d"} {
			m, _ := filepath.Glob(a.Path(filepath.Join(d, unit, "*.conf")))
			for _, f := range m {
				if _, has := dropIns[filepath.Base(f)]; !has {
					dropIns[filepath.Base(f)] = f
				}
			}
		}
	}
	for _, n := range slices.Sorted(maps.Keys(dropIns)) {
		read(dropIns[n])
	}
	return out
}
