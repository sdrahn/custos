package oshsetup

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
)

// The gateway user prepares their home before root runs the setup
// (security review 0.8, S1–S4). Nothing outside the home is read for
// them, written or given to them.

// S2: gateway.toml a link to a file only root may read. The setup refuses
// it, and the file's content does not reach the user's home.
func TestHomeLinkedGatewayTOML(t *testing.T) {
	a, _, _ := oshHost(t, "container")
	put(t, a, "/etc/shadow", "root:secret-hash:::::::\n")
	p := a.Path("/home/osh/.config/openshell/gateway.toml")
	os.Remove(p)
	if err := os.Symlink(a.Path("/etc/shadow"), p); err != nil {
		t.Fatal(err)
	}
	if err := Setup(a, Options{User: "osh", Driver: "container"}); err == nil {
		t.Error("the setup took a gateway.toml that leads out of the home")
	}
	if fi, err := os.Lstat(p); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("gateway.toml was replaced: %v", err)
	}
	if b := read(t, a, "/etc/shadow"); b != "root:secret-hash:::::::\n" {
		t.Errorf("/etc/shadow changed: %q", b)
	}
	// A link to a file in the home itself is the user's own: no harm.
	put(t, a, "/home/osh/real.toml", gatewayTOML)
	os.Remove(p)
	os.Symlink("../../real.toml", p)
	if _, err := (&setup{a: a, u: account{name: "osh", uid: 1001, gid: 1001, home: "/home/osh"}}).readHome("/home/osh/.config/openshell/gateway.toml"); err != nil {
		t.Errorf("a link inside the home: %v", err)
	}
}

// S1: the drop-in's directory a link to /etc/systemd/system. The setup
// writes nothing there and gives it to nobody.
func TestHomeLinkedDropInDir(t *testing.T) {
	a, r, _ := oshHost(t, "systemd")
	sys := a.Path("/etc/systemd/system")
	if err := os.MkdirAll(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	d := a.Path("/home/osh/.config/systemd/user")
	os.MkdirAll(d, 0o755)
	if err := os.Symlink(sys, d+"/openshell-driver-systemd.service.d"); err != nil {
		t.Fatal(err)
	}
	if err := Setup(a, Options{User: "osh", Driver: "systemd"}); err == nil {
		t.Error("the setup wrote through a link out of the home")
	}
	if _, err := os.Stat(sys + "/custos.conf"); err == nil {
		t.Error("custos.conf was written to /etc/systemd/system")
	}
	for _, c := range r.Cmds {
		if strings.Contains(c, "chown") && strings.Contains(c, "/etc/systemd/system") && !strings.Contains(c, "-R root:root") {
			t.Errorf("ran %s", c)
		}
	}
}

// S4: root's copy of the registration takes regular files only: not a
// link to a file of root's, and a FIFO does not hold the setup up.
func TestHomeRegistrationRegularFilesOnly(t *testing.T) {
	a, _, _ := oshHost(t, "systemd")
	put(t, a, "/root/.ssh/id_ed25519", "root's key")
	dir := a.Path("/home/osh/.config/openshell/gateways/openshell")
	if err := os.Symlink(a.Path("/root/.ssh/id_ed25519"), dir+"/stolen"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(dir+"/fifo", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Setup(a, Options{User: "osh", Driver: "systemd"}); err != nil {
		t.Fatal(err, a.Out)
	}
	for _, f := range []string{"stolen", "fifo"} {
		if _, err := os.Lstat(a.Path("/root/.config/openshell/gateways/openshell/" + f)); err == nil {
			t.Errorf("%s was copied", f)
		}
	}
	fi, err := os.Stat(a.Path("/root/.config/openshell/gateways/openshell/mtls/tls.key"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("tls.key: %v %v", fi, err)
	}
}

// writeHome makes missing directories and the file as the user's: each
// given through its own descriptor, opened in the confined root.
func TestWriteHomeOwnership(t *testing.T) {
	a, r, _ := oshHost(t, "container")
	s := &setup{a: a, u: account{name: "osh", uid: 1001, gid: 1001, home: "/home/osh"}}
	changed, err := s.writeHome("/home/osh/.config/new/dir/f.conf", []byte("x"), 0o640)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	for _, want := range []string{"/home/osh/.config/new 1001:1001", "/home/osh/.config/new/dir 1001:1001", "/home/osh/.config/new/dir/f.conf.custos-"} {
		if !ran(r, want) {
			t.Errorf("not: %s\n%s", want, strings.Join(r.Cmds, "\n"))
		}
	}
	if fi, err := os.Stat(a.Path("/home/osh/.config/new/dir/f.conf")); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("f.conf: %v %v", fi, err)
	}
	if changed, err := s.writeHome("/home/osh/.config/new/dir/f.conf", []byte("x"), 0o640); err != nil || changed {
		t.Errorf("again: %v %v", changed, err)
	}
	if _, err := s.writeHome("/etc/passwd", []byte("x"), 0o644); err == nil {
		t.Error("a path outside the home was written")
	}
}

// O8: a file with a second name is not read for the setup: the other
// name may be a file of someone else's, outside the home.
func TestHomeRefusesAHardLink(t *testing.T) {
	a, _, _ := oshHost(t, "container")
	put(t, a, "/etc/secret", "root's alone\n")
	p := a.Path("/home/osh/.config/openshell/gateway.toml")
	os.Remove(p)
	if err := os.Link(a.Path("/etc/secret"), p); err != nil {
		t.Skip("no hard links here:", err)
	}
	s := &setup{a: a, u: account{name: "osh", uid: 1001, gid: 1001, home: "/home/osh"}}
	if _, err := s.readHome("/home/osh/.config/openshell/gateway.toml"); err == nil || !strings.Contains(err.Error(), "hard links") {
		t.Errorf("a hard link was read: %v", err)
	}
	if _, err := s.homeFiles("/home/osh/.config/openshell"); err == nil || !strings.Contains(err.Error(), "hard links") {
		t.Errorf("a hard link was read for root's copy: %v", err)
	}
	if err := Setup(a, Options{User: "osh", Driver: "container"}); err == nil {
		t.Error("the setup took a gateway.toml with a second name")
	}
	if _, err := os.Stat(a.Path("/root/.config/openshell/gateway.toml")); err == nil {
		t.Error("the linked file was copied to root's registration")
	}
}

// O8: root's copy of the registration reads a handful of small files; a
// home with more files, more bytes or more entries is refused, also
// under --check, and nothing of it is copied.
func TestHomeFilesAreBounded(t *testing.T) {
	limits := func(files, total, entries int) {
		oldF, oldT, oldE := maxHomeFiles, maxHomeTotal, maxHomeEntries
		t.Cleanup(func() { maxHomeFiles, maxHomeTotal, maxHomeEntries = oldF, oldT, oldE })
		maxHomeFiles, maxHomeTotal, maxHomeEntries = files, total, entries
	}
	for _, c := range []struct {
		name string
		fill func(a string)
		says string
	}{
		{"files", func(dir string) {
			for i := range 40 {
				os.WriteFile(fmt.Sprintf("%s/f%02d", dir, i), []byte("x"), 0o644)
			}
		}, "more than 20 files"},
		{"bytes", func(dir string) {
			for i := range 5 {
				os.WriteFile(fmt.Sprintf("%s/big%d", dir, i), []byte(strings.Repeat("x", 1000)), 0o644)
			}
		}, "larger than 4096 bytes together"},
		{"entries", func(dir string) {
			for i := range 120 {
				os.Mkdir(fmt.Sprintf("%s/d%03d", dir, i), 0o755)
			}
		}, "more than 100 entries"},
	} {
		for _, check := range []bool{false, true} {
			a, _, _ := oshHost(t, "systemd")
			limits(20, 4096, 100)
			if err := Setup(a, Options{User: "osh", Driver: "systemd"}); err != nil {
				t.Fatalf("%s: the registration as it is does not fit the test's limits: %v", c.name, err)
			}
			c.fill(a.Path("/home/osh/.config/openshell/gateways/openshell"))
			err := Setup(a, Options{User: "osh", Driver: "systemd", Check: check})
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("%s (check %v): %v, want %q", c.name, check, err, c.says)
			}
			for _, f := range []string{"f00", "big0"} {
				if _, err := os.Stat(a.Path("/root/.config/openshell/gateways/openshell/" + f)); err == nil {
					t.Errorf("%s (check %v): %s was copied", c.name, check, f)
				}
			}
		}
	}
}

// O5: what the gateway user wrote (a value of gateway.toml, a file's
// name) reaches root's terminal quoted: no escape sequence of theirs.
func TestHomeValuesArePrintedQuoted(t *testing.T) {
	a, _, _ := oshHost(t, "container")
	esc := "\x1b]0;owned\x07\x1b[2J"
	put(t, a, "/home/osh/.config/openshell/gateway.toml", "[openshell]\nversion = 1"+esc+"\n")
	err := Setup(a, Options{User: "osh", Driver: "container"})
	if err == nil || strings.Contains(err.Error(), "\x1b") || !strings.Contains(err.Error(), `\x1b]0;owned`) {
		t.Errorf("version: %q", err)
	}
	// The driver's name the gateway used, in the note.
	a, _, _ = oshHost(t, "systemd")
	put(t, a, "/home/osh/.config/openshell/gateway.toml", "[openshell]\nversion = 2\n[openshell.gateway]\ncompute_driver = \"x"+esc+"\"\n")
	if err := Setup(a, Options{User: "osh", Driver: "systemd"}); err != nil {
		t.Fatal(err)
	}
	out := fmt.Sprint(a.Out)
	if strings.Contains(out, "\x1b") || !strings.Contains(out, `\x1b]0;owned`) {
		t.Errorf("the note: %q", out)
	}
	// A file's name, in an error about it.
	a, _, _ = oshHost(t, "systemd")
	dir := a.Path("/home/osh/.config/openshell/gateways/openshell")
	os.WriteFile(dir+"/big"+esc, []byte(strings.Repeat("x", maxHomeFile+1)), 0o644)
	err = Setup(a, Options{User: "osh", Driver: "systemd"})
	if err == nil || strings.Contains(err.Error(), "\x1b") || !strings.Contains(err.Error(), `\x1b]0;owned`) {
		t.Errorf("a file's name: %q", err)
	}
}
