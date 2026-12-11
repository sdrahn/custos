// Package knowledge is the store of learnings behind the gateway's server
// custos-knowledge (CONTRACT.md §9a): entries a learner proposes from
// finished activities and a person approves, rejects or expires. The
// server (internal/knowledge/server) proposes and searches; agent-admin
// decides. Both read and write the entries through this package, one
// JSON file each in Dir.
//
// A learning store is a lasting route for prompt injection, so an entry
// rests on outcomes a person confirmed (sources), holds no copied quotes,
// is found only once a person approved it, and expires.
package knowledge

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sdrahn/custos/internal/config"
)

// Dir is where the entries are, the server's account's (0700).
const Dir = "/var/lib/custos/knowledge"

const (
	// MaxText is the most an entry's text may have, in bytes.
	MaxText = 2048
	// Lifetime is how long an approval holds: an entry is found for this
	// long after a person approved it, unless approved again.
	Lifetime = 90 * 24 * time.Hour
	// MaxSources and MaxApplies bound a proposal.
	MaxSources = 10
	MaxApplies = 16
)

// The states of an entry.
const (
	Proposed = "proposed"
	Approved = "approved"
	Rejected = "rejected"
	Expired  = "expired"
)

// Entry is a learning.
type Entry struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	AppliesTo AppliesTo `json:"applies_to"`
	Sources   []Source  `json:"sources"`
	// State is as stored; Now gives it at a time (an approval expires).
	State      string     `json:"state"`
	ProposedBy string     `json:"proposed_by"`
	Proposed   time.Time  `json:"proposed"`
	DecidedBy  string     `json:"decided_by,omitempty"`
	Decided    *time.Time `json:"decided,omitempty"`
	Expires    *time.Time `json:"expires,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

// AppliesTo is what an entry is about: units, playbooks.
type AppliesTo struct {
	Units     []string `json:"units,omitempty" jsonschema:"systemd units the learning is about, e.g. nginx.service"`
	Playbooks []string `json:"playbooks,omitempty" jsonschema:"diagnostic playbooks the learning is about, e.g. disk-pressure"`
}

// Source is an activity an entry rests on: its diagnosis report's
// evidence and a person's feedback on it, as the journal had them when
// the entry was proposed.
type Source struct {
	Agent    string    `json:"agent"`
	Activity string    `json:"activity"`
	Evidence []string  `json:"evidence,omitempty"`
	Feedback *Feedback `json:"feedback,omitempty"`
}

// Feedback is a person's feedback on a report (CONTRACT.md §4a), as
// agent-admin feedback recorded it.
type Feedback struct {
	By         string            `json:"by"`
	At         time.Time         `json:"at"`
	Hypotheses map[string]string `json:"hypotheses,omitempty"`
	Plan       string            `json:"plan,omitempty"`
	Executed   bool              `json:"executed,omitempty"`
	Comment    string            `json:"comment,omitempty"`
}

// Confirms says whether the feedback confirms the outcome: a hypothesis
// confirmed, or the plan carried out.
func (f *Feedback) Confirms() bool {
	if f == nil {
		return false
	}
	for _, v := range f.Hypotheses {
		if v == "confirmed" {
			return true
		}
	}
	return f.Executed
}

// Now is the entry's state at now: an approval past its expiry is
// expired.
func (e Entry) Now(now time.Time) string {
	if e.State == Approved && e.Expires != nil && !now.Before(*e.Expires) {
		return Expired
	}
	return e.State
}

var (
	idRE       = regexp.MustCompile(`^k-[0-9a-f]{16}$`)
	activityRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,79}$`)
	evidenceRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	// unitRE is a unit name, or a template's (foo@.service).
	unitRE     = regexp.MustCompile(`^[A-Za-z0-9:_.@\\-]{1,255}\.(service|socket|timer|mount|path|target|slice|scope|swap|device|automount)$`)
	playbookRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
)

// ValidID says whether id is an entry's id (it goes into a path).
func ValidID(id string) bool { return idRE.MatchString(id) }

// ValidActivity says whether id is an activity's id.
func ValidActivity(id string) bool { return activityRE.MatchString(id) }

// NewID is a new entry's id.
func NewID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return "k-" + hex.EncodeToString(b)
}

// Check is what a proposal must hold, before its sources are looked up:
// a text of at most MaxText bytes on one subject, what it applies to,
// and the activities it rests on. The text has no control characters but
// the newline, and no format characters (unicode.Cf: bidirectional
// overrides and isolates, zero-width characters): those would make it
// read differently to the person who approves it than to the agents
// that find it, and hide a copied quote from Copies.
func Check(text string, to AppliesTo, sources []Source) error {
	t := strings.TrimSpace(text)
	switch {
	case t == "":
		return errors.New("text: empty")
	case len(t) > MaxText:
		return fmt.Errorf("text: %d bytes, at most %d", len(t), MaxText)
	case !utf8.ValidString(t):
		return errors.New("text: not UTF-8")
	case strings.ContainsFunc(t, func(r rune) bool { return unicode.Is(unicode.Cc, r) && r != '\n' }):
		return errors.New("text: has control characters")
	case strings.ContainsFunc(t, func(r rune) bool { return unicode.Is(unicode.Cf, r) }):
		return errors.New("text: has format characters (bidirectional or zero-width), which read differently than they look")
	}
	if len(to.Units)+len(to.Playbooks) == 0 {
		return errors.New("applies_to: name the units or playbooks the learning is about")
	}
	if len(to.Units)+len(to.Playbooks) > MaxApplies {
		return fmt.Errorf("applies_to: at most %d units and playbooks", MaxApplies)
	}
	for _, u := range to.Units {
		if !unitRE.MatchString(u) {
			return fmt.Errorf("applies_to: %q is not a unit name", u)
		}
	}
	for _, p := range to.Playbooks {
		if !playbookRE.MatchString(p) {
			return fmt.Errorf("applies_to: %q is not a playbook name", p)
		}
	}
	if len(sources) == 0 {
		return errors.New("sources: name the finished activities the learning rests on")
	}
	if len(sources) > MaxSources {
		return fmt.Errorf("sources: at most %d", MaxSources)
	}
	for _, s := range sources {
		if !config.ValidName(s.Agent) {
			return fmt.Errorf("sources: %q is not an agent", s.Agent)
		}
		if !ValidActivity(s.Activity) {
			return fmt.Errorf("sources: %q is not an activity id", s.Activity)
		}
		if len(s.Evidence) == 0 {
			return fmt.Errorf("sources: activity %s: name the evidence of its report the learning rests on", s.Activity)
		}
		for _, e := range s.Evidence {
			if !evidenceRE.MatchString(e) {
				return fmt.Errorf("sources: activity %s: %q is not an evidence id", s.Activity, e)
			}
		}
	}
	return nil
}

// QuoteMin is the length from which a quote of a report is a copied quote
// when the text has it.
const QuoteMin = 20

// Copies says whether text has one of the quotes (compared with runs of
// white space as one space, ignoring case and format characters, which
// show as nothing): an entry says what was
// learnt in its own words, never as tool output, which an injection
// would ride on.
func Copies(text string, quotes []string) (string, bool) {
	t := fold(text)
	for _, q := range quotes {
		if f := fold(q); len(f) >= QuoteMin && strings.Contains(t, f) {
			return q, true
		}
	}
	return "", false
}

func fold(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// Store is the entries in a directory.
type Store struct{ Dir string }

func (s Store) path(id string) string { return filepath.Join(s.Dir, id+".json") }

// Get is the entry id; os.ErrNotExist when there is none.
func (s Store) Get(id string) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a learning's id", id)
	}
	b, err := os.ReadFile(s.path(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Entry{}, fmt.Errorf("no learning %s: %w", id, os.ErrNotExist)
		}
		return Entry{}, err
	}
	var e Entry
	if err := json.Unmarshal(b, &e); err != nil || e.ID != id {
		return Entry{}, fmt.Errorf("learning %s: its file does not hold it", id)
	}
	return e, nil
}

// List is every entry, oldest first. A directory not there is none.
func (s Store) List() ([]Entry, error) {
	ds, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, d := range ds {
		id, ok := strings.CutSuffix(d.Name(), ".json")
		if !ok || !ValidID(id) {
			continue
		}
		e, err := s.Get(id)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Proposed.Before(out[j].Proposed) })
	return out, nil
}

// Put writes the entry, replacing it at once (a new file renamed over
// the old), readable by the server's account.
func (s Store) Put(e Entry) error {
	if !ValidID(e.ID) {
		return fmt.Errorf("%q is not a learning's id", e.ID)
	}
	b, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Dir, ".tmp-"+e.ID+"-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path(e.ID))
}

// Match is how well the entry matches a search: by unit and playbook
// (each one named must be among what it applies to) and by the words of
// query (at least one, the more the better); 0 is none.
func (e Entry) Match(query, unit, playbook string) int {
	if unit != "" && !contains(e.AppliesTo.Units, unit) {
		return 0
	}
	if playbook != "" && !contains(e.AppliesTo.Playbooks, playbook) {
		return 0
	}
	score := 1
	if words := strings.Fields(strings.ToLower(query)); len(words) > 0 {
		hay := strings.ToLower(e.Text + " " + strings.Join(e.AppliesTo.Units, " ") + " " + strings.Join(e.AppliesTo.Playbooks, " "))
		hits := 0
		for _, w := range words {
			if w = strings.Trim(w, ".,;:!?\"'()"); len(w) >= 3 && strings.Contains(hay, w) {
				hits++
			}
		}
		if hits == 0 {
			return 0
		}
		score += hits
	}
	return score
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
