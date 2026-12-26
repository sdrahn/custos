package host

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// One holder at a time, whoever asks: the lock is the kernel's, on a
// file below root's own runtime directory.
func TestLock(t *testing.T) {
	h := &Host{Root: t.TempDir()}
	var mu sync.Mutex
	inside, most := 0, 0
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, err := h.Lock("agent-pp")
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			inside++
			most = max(most, inside)
			mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			mu.Lock()
			inside--
			mu.Unlock()
			unlock()
		}()
	}
	wg.Wait()
	if most != 1 {
		t.Errorf("%d held the lock at once", most)
	}
	if st, err := os.Stat(h.Path(LockDir)); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("the locks' directory: %v %v", st, err)
	}
	// Another name is another lock.
	u1, err := h.Lock("agent-pp")
	if err != nil {
		t.Fatal(err)
	}
	u2, err := h.Lock("agent-other")
	if err != nil {
		t.Fatal(err)
	}
	u2()
	// A lock that stays held is an error after the wait, not a pass.
	defer func(d time.Duration) { LockWait = d }(LockWait)
	LockWait = 50 * time.Millisecond
	if _, err := h.Lock("agent-pp"); err == nil || !strings.Contains(err.Error(), "held by another agent-admin") {
		t.Errorf("a held lock: %v", err)
	}
	u1()
	u3, err := h.Lock("agent-pp")
	if err != nil {
		t.Errorf("after its release: %v", err)
	} else {
		u3()
	}
	for _, bad := range []string{"", "../x", "a/b"} {
		if _, err := h.Lock(bad); err == nil {
			t.Errorf("lock %q taken", bad)
		}
	}
}
