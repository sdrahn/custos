// Package promotion is agent-admin's promotion path (CONTRACT.md §6a): a
// task category's readiness, promoting it to act within an envelope and
// demoting it, the review of what it did without approval, the demotion
// evaluator, and the feedback on diagnosis reports (§4a).
package promotion

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sdrahn/custos/internal/admin"
	"github.com/sdrahn/custos/internal/category"
	"github.com/sdrahn/custos/internal/host"
	"github.com/sdrahn/custos/internal/journal"
)

// Task categories and the promotion path (CONTRACT.md §6a, O11).

// Promotion is promote's input.
type Promotion struct {
	Envelope []byte
	// Reason is the person's; required with DespiteReadiness.
	Reason string
	// DespiteReadiness promotes although readiness is not met (§6a).
	DespiteReadiness bool
}

// Promote moves a category of an agent to bounded within an envelope.
func Promote(a *admin.Admin, name, cat, by string, p Promotion) error {
	if err := host.CheckName(name); err != nil {
		return err
	}
	if err := a.CheckCategory(cat); err != nil {
		return err
	}
	if cat == admin.Diagnostics {
		return errors.New("category diagnostics only reads: its calls need no approval, so it is never promoted")
	}
	if err := a.CheckCategoryEnabled(name, cat); err != nil {
		return err
	}
	env, err := category.ParseEnvelope(p.Envelope)
	if err != nil {
		return err
	}
	if p.DespiteReadiness && strings.TrimSpace(p.Reason) == "" {
		return errors.New("--despite-readiness needs --reason TEXT")
	}
	// What the agent's data must say, and the mode the category has.
	check := func(d *admin.GatewayData) (from string, err error) {
		if d.Mode == "advisory" {
			return "", fmt.Errorf("agent %s is advisory, which caps every category: set its mode to supervised first", name)
		}
		if !hasCategory(d, cat) {
			return "", fmt.Errorf("agent %s has no permission in category %s: give it one (permissions, category: %s) first", name, cat, cat)
		}
		from = "supervised"
		if c := d.Categories[cat]; c != nil && c.Mode != "" {
			from = c.Mode
		}
		if from == "bounded" && sameEnvelope(a, d.Categories[cat].Envelope, env) {
			return "", fmt.Errorf("agent %s: category %s is already bounded with this envelope", name, cat)
		}
		return from, nil
	}
	d, err := a.ReadGateway(name)
	if err != nil {
		return err
	}
	if _, err := check(d); err != nil {
		return err
	}
	rep, err := Readiness(a, name, cat)
	if err != nil {
		return err
	}
	ready := rep.Categories[cat]
	if !ready.Ready && !p.DespiteReadiness {
		return fmt.Errorf("agent %s: category %s is not ready (%s); see agent-admin readiness %s %s, or promote with --despite-readiness --reason TEXT",
			name, cat, strings.Join(ready.Unmet, "; "), name, cat)
	}
	readinessJSON, _ := json.Marshal(ready)
	id := "p-" + a.Secret()
	if len(id) > 18 {
		id = id[:18]
	}
	// The demotion evaluator must run while any category is bounded:
	// without it nothing demotes the category, so no promotion then.
	if err := a.Run(nil, "systemctl", "enable", "--now", "custos-demote.timer"); err != nil {
		return fmt.Errorf("agent %s: category %s is not promoted: custos-demote.timer could not be enabled (%w), and nothing would demote it automatically", name, cat, err)
	}
	// To the nanosecond: the review and the evaluator count the records
	// after it (journal timestamps are microseconds), and a decline in the
	// same second just before the promotion must not count against it.
	now := a.Now().UTC().Format(time.RFC3339Nano)
	// The readiness measures took their time reading the journal: the
	// data is read again under its lock and checked again, so that a
	// pause, a lower mode, fewer permissions or a demotion written
	// meanwhile stay (admin.UpdateGateway).
	var from string
	if err := a.UpdateGateway(name, func(d *admin.GatewayData) (bool, error) {
		var err error
		if from, err = check(d); err != nil {
			return false, err
		}
		if d.Categories == nil {
			d.Categories = map[string]*category.State{}
		}
		d.Categories[cat] = &category.State{Mode: "bounded", Envelope: env, PromotedBy: by + " " + now, Promotion: id}
		return false, nil
	}); err != nil {
		return err
	}
	a.Record(journal.CategoryPromoted, name, fmt.Sprintf("%s promoted %s of agent %s to bounded", by, cat, name), journal.Fields{
		"CATEGORY": cat, "PROMOTION": id, "MODE_FROM": from, "MODE_TO": "bounded", "BY": by,
		"REASON": p.Reason, "ENVELOPE_SHA256": category.EnvelopeHash(env), "READINESS": string(readinessJSON),
	})
	fmt.Fprintf(a.Out, "agent %s: category %s is bounded within its envelope (promotion %s)\n", name, cat, id)
	return nil
}

// Demote moves a category back to supervised; its envelope stays for a
// later promotion.
func Demote(a *admin.Admin, name, cat, by, reason string) error {
	if err := host.CheckName(name); err != nil {
		return err
	}
	var c *category.State
	if err := a.UpdateGateway(name, func(d *admin.GatewayData) (bool, error) {
		c = d.Categories[cat]
		if c == nil || c.Mode != "bounded" {
			return false, fmt.Errorf("agent %s: category %s is not promoted", name, cat)
		}
		c.Mode = "supervised"
		c.DemotedBy = by + " " + a.Now().UTC().Format(time.RFC3339Nano)
		return true, nil
	}); err != nil {
		return err
	}
	a.Record(journal.CategoryDemoted, name, fmt.Sprintf("%s demoted %s of agent %s to supervised", by, cat, name), journal.Fields{
		"CATEGORY": cat, "PROMOTION": c.Promotion, "MODE_FROM": "bounded", "MODE_TO": "supervised", "BY": by,
		"REASON": reason, "ENVELOPE_SHA256": category.EnvelopeHash(c.Envelope),
	})
	fmt.Fprintf(a.Out, "agent %s: category %s is supervised\n", name, cat)
	return nil
}

func hasCategory(d *admin.GatewayData, cat string) bool {
	for _, p := range d.Permissions {
		if p["category"] == cat {
			return true
		}
	}
	return false
}

func sameEnvelope(a *admin.Admin, x, y *category.Envelope) bool {
	return category.EnvelopeHash(x) == category.EnvelopeHash(y)
}
