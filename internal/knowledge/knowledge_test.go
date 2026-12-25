package knowledge

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
	// So do the other characters that do not show (I4): the quote is
	// found with any of them in it.
	for name, c := range unseenExamples {
		if _, ok := Copies("The journal grew: archived and act"+c+"ive jour"+c+c+"nals take up 11.0G here.", quotes); !ok {
			t.Errorf("a quote with %s (%+q) in it is a copy", name, c)
		}
		if _, ok := Copies("Archived and active journals take up 11.0G", []string{strings.Repeat(c, 20) + "98%"}); ok {
			t.Errorf("%s (%+q) makes a short quote long", name, c)
		}
	}
	// What a language writes with stays: a combining mark, a letter with one.
	if _, ok := Copies("Der Dienst lief u\u0308ber 90 %: zu viele offene Dateien.", []string{"Der Dienst lief uber 90 %: zu viele"}); ok {
		t.Error("a combining mark was dropped")
	}
}

// unseenExamples are characters a reader does not see or cannot tell
// from a space, one of each kind: all but the tags and the Mongolian
// vowel separator (format characters, Cf) passed Check and hid a copied
// quote (security review before 1.0, I4).
var unseenExamples = map[string]string{
	"a variation selector":             "\ufe0f",
	"the first variation selector":     "\ufe00",
	"a supplementary selector":         "\U000e0100",
	"the last supplementary selector":  "\U000e01ef",
	"the combining grapheme joiner":    "\u034f",
	"a Hangul choseong filler":         "\u115f",
	"a Hangul jungseong filler":        "\u1160",
	"a Hangul filler":                  "\u3164",
	"a halfwidth Hangul filler":        "\uffa0",
	"the Braille blank":                "\u2800",
	"a Khmer inherent vowel":           "\u17b4",
	"another Khmer inherent vowel":     "\u17b5",
	"a Mongolian variation selector":   "\u180b",
	"the Mongolian vowel separator":    "\u180e",
	"a Mongolian variation selector 4": "\u180f",
	"a line separator":                 "\u2028",
	"a paragraph separator":            "\u2029",
	"a tag character":                  "\U000e0041",
	"the language tag":                 "\U000e0001",
	"a private use character":          "\ue000",
	"a supplementary private use one":  "\U000f0000",
	"an unassigned code point":         "\u0378",
	"a noncharacter":                   "\ufdd0",
	"a reserved ignorable":             "\ufff0",
}

func TestCheckRefusesWhatDoesNotShow(t *testing.T) {
	to := AppliesTo{Units: []string{"nginx.service"}}
	for name, c := range unseenExamples {
		err := Check("Restart ng"+c+"inx after the cache is cleared.", to, src())
		// The tags and the Mongolian vowel separator are format
		// characters too, refused as those.
		if err == nil || !(strings.Contains(err.Error(), "does not show") || strings.Contains(err.Error(), "format characters")) {
			t.Errorf("%s (%+q): %v", name, c, err)
		}
	}
	// Text as languages write it is text: combining marks, scripts with
	// them, CJK, an emoji without a selector, a no-break space.
	for _, ok := range []string{
		"Der Dienst lief u\u0308ber 90 %.",
		"सेवा पुनः आरंभ करें।",
		"خدمة nginx تتوقف عند امتلاء القرص.",
		"ディスクが満杯になると nginx は起動しません。",
		"Về sau: kiểm tra /var trước.",
		"Check /var first \U0001f600 then restart.",
		"Limit it to 1\u00a0GiB.",
	} {
		if err := Check(ok, to, src()); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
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
	all, bad, err := s.List()
	if err != nil || len(bad) != 0 || len(all) != 1 || all[0].State != Approved {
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
	if l, _, err := (Store{Dir: "/nonexistent"}).List(); err != nil || l != nil {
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

// The entries' directory is the server's account's, and root reads it
// too: a link, a FIFO, a device or a file without end in an entry's
// place is refused, not followed or read to no end, and the other
// entries are still listed (security review before 1.0, I9).
func TestStoreReadsOnlyEntries(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	good := Entry{ID: "k-00000000000000aa", Text: "x", State: Proposed, Proposed: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	if err := s.Put(good); err != nil {
		t.Fatal(err)
	}
	// Elsewhere, an entry as its file would hold it: a link to it is not
	// followed either.
	b, _ := os.ReadFile(s.path(good.ID))
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	os.WriteFile(target, []byte(strings.Replace(string(b), good.ID, "k-00000000000000b1", 1)), 0o644)
	if err := os.Symlink(target, s.path("k-00000000000000b1")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/zero", s.path("k-00000000000000b2")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(s.path("k-00000000000000b3"), 0o644); err != nil {
		t.Fatal(err)
	}
	big := append([]byte(`{"id":"k-00000000000000b4","text":"`), []byte(strings.Repeat("x", MaxFile))...)
	os.WriteFile(s.path("k-00000000000000b4"), append(big, `"}`...), 0o644)
	os.Mkdir(s.path("k-00000000000000b5"), 0o755)

	var all []Entry
	var bad []error
	var err error
	done := make(chan struct{})
	go func() { all, bad, err = s.List(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("List does not end: it waits on a FIFO or reads a device")
	}
	if err != nil || len(all) != 1 || all[0].ID != good.ID {
		t.Fatalf("the entries: %+v, %v", all, err)
	}
	var said []string
	for _, e := range bad {
		said = append(said, e.Error())
	}
	got := strings.Join(said, "\n")
	for _, want := range []string{
		"learning k-00000000000000b1: its file is a link",
		"learning k-00000000000000b2: its file is a link",
		"learning k-00000000000000b3: its file is no regular file",
		"learning k-00000000000000b4: its file has more than 256 KiB",
		"learning k-00000000000000b5: its file is no regular file",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("not reported: %s\nin:\n%s", want, got)
		}
	}
	if len(bad) != 5 {
		t.Errorf("%d entries left out:\n%s", len(bad), got)
	}
	if _, err := s.Get("k-00000000000000b1"); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Errorf("a link read as an entry: %v", err)
	}
}

// The digest is of what an entry says, not of its state.
func TestDigest(t *testing.T) {
	e := Entry{ID: "k-00000000000000aa", Text: "Limit the journal first.", AppliesTo: AppliesTo{Units: []string{"systemd-journald.service"}}, Sources: src(), State: Proposed}
	// sha256sum of this JSON, as any other program computes it.
	const said = `{"text":"Limit the journal first.","applies_to":{"units":["systemd-journald.service"]},"sources":[{"agent":"web-triage","activity":"e-1","evidence":["e1"]}]}`
	sum := sha256.Sum256([]byte(said))
	d := e.Digest()
	if d != hex.EncodeToString(sum[:]) || d != "dfd54769ae5f3bde55ccd94c737c8c3381ac89baf1dcdefd774a540b724df2da" {
		t.Errorf("digest %s", d)
	}
	same := e
	now := time.Now()
	same.State, same.DecidedBy, same.Decided, same.Reason = Approved, "carol", &now, "r"
	if same.Digest() != d {
		t.Error("the digest changes with the state")
	}
	for what, other := range map[string]Entry{
		"text":       {Text: e.Text + " Then restart.", AppliesTo: e.AppliesTo, Sources: e.Sources},
		"applies_to": {Text: e.Text, AppliesTo: AppliesTo{Units: []string{"sshd.service"}}, Sources: e.Sources},
		"sources":    {Text: e.Text, AppliesTo: e.AppliesTo, Sources: []Source{{Agent: "web-triage", Activity: "e-2", Evidence: []string{"e1"}}}},
	} {
		if other.Digest() == d {
			t.Errorf("the digest does not change with the %s", what)
		}
	}
}
