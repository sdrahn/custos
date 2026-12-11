package knowledge

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func src() []Source {
	return []Source{{Agent: "web-triage", Activity: "e-1", Evidence: []string{"e1"}}}
}

func TestCheck(t *testing.T) {
	to := AppliesTo{Units: []string{"nginx.service"}, Playbooks: []string{"service-health"}}
	if err := Check("nginx fails when its cache directory is full.", to, src()); err != nil {
		t.Fatal(err)
	}
	// Lines, and text beyond ASCII, are text.
	if err := Check("nginx fails when its cache is full.\nCheck /var/cache/nginx – über 90 %.", to, src()); err != nil {
		t.Fatal(err)
	}
	for what, err := range map[string]error{
		"empty":           Check("  ", to, src()),
		"too long":        Check(strings.Repeat("x", MaxText+1), to, src()),
		"control":         Check("a\x1b[31mb", to, src()),
		"DEL":             Check("a\x7fb", to, src()),
		"C1 control":      Check("a\u009b31mb", to, src()),
		"bidi override":   Check("restart \u202egnirts\u202c it", to, src()),
		"bidi isolate":    Check("restart \u2066x\u2069 it", to, src()),
		"zero width":      Check("re\u200bstart it", to, src()),
		"word joiner":     Check("re\u2060start it", to, src()),
		"BOM":             Check("\ufeffrestart it", to, src()),
		"applies to none": Check("x", AppliesTo{}, src()),
		"not a unit":      Check("x", AppliesTo{Units: []string{"nginx; rm"}}, src()),
		"not a playbook":  Check("x", AppliesTo{Playbooks: []string{"../x"}}, src()),
		"no sources":      Check("x", to, nil),
		"not an agent":    Check("x", to, []Source{{Agent: "../x", Activity: "e-1", Evidence: []string{"e1"}}}),
		"no evidence":     Check("x", to, []Source{{Agent: "a1", Activity: "e-1"}}),
		"not an activity": Check("x", to, []Source{{Agent: "a1", Activity: "e 1", Evidence: []string{"e1"}}}),
	} {
		if err == nil {
			t.Errorf("%s: no error", what)
		}
	}
}

func TestCopies(t *testing.T) {
	quotes := []string{"Archived and active journals take up 11.0G", "98%"}
	if _, ok := Copies("The journal grew: archived  and ACTIVE journals take up 11.0G here.", quotes); !ok {
		t.Error("a quote with other spacing and case is a copy")
	}
	if _, ok := Copies("The journal had no size limit; 98% of /var was used.", quotes); ok {
		t.Error("a short quote is no copy")
	}
	// A format character shows as nothing: the quote is still there.
	if _, ok := Copies("The journal grew: archived and act\u200bive journals take up 11.0G here.", quotes); !ok {
		t.Error("a quote with a zero-width character in it is a copy")
	}
	if _, ok := Copies("Archived and active journals take up 11.0G", []string{"\u200b\u200b\u200b\u200b\u200b\u200b\u200b\u200b\u200b\u200b98%"}); ok {
		t.Error("format characters make a short quote long")
	}
}

func TestStoreAndState(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	e := Entry{ID: NewID(), Text: "x", State: Proposed, Proposed: now}
	if !ValidID(e.ID) {
		t.Fatalf("id %q", e.ID)
	}
	if err := s.Put(e); err != nil {
		t.Fatal(err)
	}
	exp := now.Add(Lifetime)
	e.State, e.Decided, e.Expires = Approved, &now, &exp
	if err := s.Put(e); err != nil {
		t.Fatal(err)
	}
	all, err := s.List()
	if err != nil || len(all) != 1 || all[0].State != Approved {
		t.Fatalf("%+v %v", all, err)
	}
	if st, err := os.Stat(s.path(e.ID)); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("%v %v", st, err)
	}
	if all[0].Now(exp.Add(-time.Second)) != Approved || all[0].Now(exp) != Expired {
		t.Error("an approval expires after Lifetime")
	}
	if _, err := s.Get("k-0000000000000000"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing entry: %v", err)
	}
	if _, err := s.Get("../x"); err == nil {
		t.Error("a path as id")
	}
	if l, err := (Store{Dir: "/nonexistent"}).List(); err != nil || l != nil {
		t.Errorf("no directory: %v %v", l, err)
	}
}

func TestMatch(t *testing.T) {
	e := Entry{Text: "nginx fails to start when /var/cache/nginx is full", AppliesTo: AppliesTo{Units: []string{"nginx.service"}, Playbooks: []string{"service-health"}}}
	if e.Match("", "nginx.service", "") == 0 || e.Match("", "", "service-health") == 0 {
		t.Error("by unit, by playbook")
	}
	if e.Match("", "php-fpm.service", "") != 0 || e.Match("database slow", "", "") != 0 {
		t.Error("another unit, other words")
	}
	if e.Match("nginx cache full", "", "") <= e.Match("nginx", "", "") {
		t.Error("more words match better")
	}
}
