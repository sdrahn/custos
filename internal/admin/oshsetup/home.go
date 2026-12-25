package oshsetup

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// The setup runs as root but reads and writes in the home of OpenShell's
// gateway user, which that user controls. Every access there goes through
// an os.Root opened on the home: a path is resolved inside it, so a
// symbolic link the user put there cannot lead root to a file outside
// (/etc/shadow, /etc/systemd/system). Only regular files are read, never a
// FIFO or a device; a file is written as a new one, owned by the user
// through its descriptor before it is renamed into place, never by a
// chown of a path the user could have swapped (security review 0.8,
// S1–S4).

// maxHomeFile is the largest file the setup reads from the home: its
// configuration and certificates are a few kilobytes.
const maxHomeFile = 1 << 20

// The registration root copies for itself (homeFiles) is a handful of
// small files: a home with more is not read into memory and into /root,
// nor walked without end (security review 1.0, O8). Variables for the
// tests.
var (
	maxHomeFiles   = 256
	maxHomeTotal   = 8 << 20
	maxHomeEntries = 4096
)

// fchown gives a file or directory to the user, through its descriptor;
// tests replace it, as a test does not run as root.
var fchown = func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }

// quoteErr is err with the file names of the user's home in it quoted:
// they are the user's to choose, escape sequences for root's terminal
// included (security review 1.0, O5).
func quoteErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s %q: %w", pe.Op, pe.Path, pe.Err)
	}
	return err
}

// homeRel is path relative to the user's home; path must be inside it.
func (s *setup) homeRel(path string) (string, error) {
	rel, err := filepath.Rel(s.u.home, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%s: not in %s's home %s", path, s.u.name, s.u.home)
	}
	return rel, nil
}

func (s *setup) openHome() (*os.Root, error) {
	r, err := os.OpenRoot(s.a.Path(s.u.home))
	if err != nil {
		return nil, fmt.Errorf("%s's home: %w", s.u.name, err)
	}
	return r, nil
}

// readHome reads a regular file in the user's home.
func (s *setup) readHome(path string) ([]byte, error) {
	rel, err := s.homeRel(path)
	if err != nil {
		return nil, err
	}
	r, err := s.openHome()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := readRegular(r, rel)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, quoteErr(err))
	}
	return b, err
}

// readRegular reads name in r if it is a regular file: opened without
// waiting (a FIFO would block), then checked on the open descriptor.
func readRegular(r *os.Root, name string) ([]byte, error) {
	f, err := r.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file (%s)", fi.Mode().Type())
	}
	// A second name for it may be outside the home: a file of someone
	// else's that the user linked here (where the kernel lets them,
	// fs.protected_hardlinks=0).
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 {
		return nil, fmt.Errorf("has %d hard links: a file read for the setup has one name", st.Nlink)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxHomeFile+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxHomeFile {
		return nil, fmt.Errorf("larger than %d bytes", maxHomeFile)
	}
	return b, nil
}

// writeHome makes a file in the user's home have content, as the user's
// file with mode; missing directories are made as the user's. It says
// whether the file changed.
func (s *setup) writeHome(path string, content []byte, mode os.FileMode) (bool, error) {
	rel, err := s.homeRel(path)
	if err != nil {
		return false, err
	}
	r, err := s.openHome()
	if err != nil {
		return false, err
	}
	defer r.Close()
	if old, err := readRegular(r, rel); err == nil && bytes.Equal(old, content) {
		return false, nil
	}
	if s.o.Check {
		return true, nil
	}
	if err := s.homeDirs(r, filepath.Dir(rel)); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	tmp := fmt.Sprintf("%s.custos-%d.tmp", rel, os.Getpid())
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	done := false
	defer func() {
		if !done {
			f.Close()
			r.Remove(tmp)
		}
	}()
	for _, step := range []func() error{
		func() error { return fchown(f, s.u.uid, s.u.gid) },
		func() error { return f.Chmod(mode) },
		func() error { _, err := f.Write(content); return err },
		f.Sync,
		f.Close,
	} {
		if err := step(); err != nil {
			return false, fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := r.Rename(tmp, rel); err != nil {
		r.Remove(tmp)
		done = true
		return false, fmt.Errorf("%s: %w", path, err)
	}
	done = true
	return true, nil
}

// homeDirs makes the missing directories of dir (relative to the home),
// each as the user's.
func (s *setup) homeDirs(r *os.Root, dir string) error {
	if dir == "." {
		return nil
	}
	p := ""
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
		p = filepath.Join(p, part)
		if _, err := r.Stat(p); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := r.Mkdir(p, 0o755); err != nil {
			return err
		}
		if err := s.giveDir(r, p); err != nil {
			return err
		}
	}
	return nil
}

// giveDir gives the directory just made to the user, through its
// descriptor: opened as a directory without following a link, and still
// the one made here (its owner), not something the user put in its
// place meanwhile.
func (s *setup) giveDir(r *os.Root, p string) error {
	f, err := r.OpenFile(p, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !fi.IsDir() || !ok || int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("%q is not the directory the setup made", p)
	}
	return fchown(f, s.u.uid, s.u.gid)
}

// homeFiles are the regular files below dir in the user's home, by their
// path relative to dir. Symbolic links, FIFOs and devices are left out.
// More files, more bytes or more entries than a registration has are an
// error, before they are read: also with --check.
func (s *setup) homeFiles(dir string) (map[string][]byte, error) {
	rel, err := s.homeRel(dir)
	if err != nil {
		return nil, err
	}
	r, err := s.openHome()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	sub, err := r.OpenRoot(rel)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, quoteErr(err))
	}
	defer sub.Close()
	files := map[string][]byte{}
	entries, total := 0, 0
	err = fs.WalkDir(sub.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return quoteErr(err)
		}
		if entries++; entries > maxHomeEntries {
			return fmt.Errorf("%s has more than %d entries: not OpenShell's registration", dir, maxHomeEntries)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if len(files) >= maxHomeFiles {
			return fmt.Errorf("%s has more than %d files: not OpenShell's registration", dir, maxHomeFiles)
		}
		b, err := readRegular(sub, p)
		if err != nil {
			return fmt.Errorf("%s: %q: %w", dir, p, quoteErr(err))
		}
		if total += len(b); total > maxHomeTotal {
			return fmt.Errorf("the files in %s are larger than %d bytes together: not OpenShell's registration", dir, maxHomeTotal)
		}
		files[p] = b
		return nil
	})
	return files, err
}
