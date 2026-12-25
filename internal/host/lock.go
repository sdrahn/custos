package host

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// LockDir holds agent-admin's locks: root's alone, and gone at boot.
const LockDir = "/run/custos/lock"

// LockWait is how long Lock waits for a lock another agent-admin holds.
var LockWait = 30 * time.Second

// Lock takes the exclusive lock of that name (an agent's gateway data,
// say) and returns what gives it back. Two agent-admin that read, change
// and write the same file take turns by it: the one that waits reads
// what the other wrote. A lock that is not free within LockWait is an
// error; nothing is written without it.
func (h *Host) Lock(name string) (unlock func(), err error) {
	if name == "" || strings.ContainsAny(name, "/\x00") {
		return nil, fmt.Errorf("%q is no lock's name", name)
	}
	dir := h.Path(LockDir)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, name+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(LockWait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, fmt.Errorf("locking %s: %w", f.Name(), err)
		}
		if !time.Now().Before(deadline) {
			f.Close()
			return nil, fmt.Errorf("%s is held by another agent-admin for more than %s: nothing was changed, try again", f.Name(), LockWait)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
