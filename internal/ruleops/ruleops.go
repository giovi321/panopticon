// Package ruleops holds what changing a rule takes, once: the checks and
// the store path behind POST /api/rules, PATCH /api/rules/{id}, DELETE
// /api/rules/{id} and the rule tests, called by the HTTP handlers and by
// the MCP write tools alike, so neither can validate differently.
package ruleops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	actorpkg "github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/ruletest"
)

// MaxTestDays is the longest span a rule test may ask for.
const MaxTestDays = 14

// TestTimeout bounds one rule test.
const TestTimeout = 2 * time.Minute

// ErrBusy means the two slots for rule tests are taken.
var ErrBusy = errors.New("two rule tests are running; try again when one has finished")

// ErrNoTests means rule tests are off: no history source is configured.
var ErrNoTests = errors.New("rule tests are off: no history source")

// Ops changes and tests rules.
type Ops struct {
	Engine *engine.Engine
	// KnownChannel says whether a channel id exists in the config; nil
	// accepts any.
	KnownChannel func(id string) bool
	// Tester replays rules over history; nil, or one whose fetcher has no
	// source (sources can change at run time), switches the tests off.
	Tester *ruletest.Tester
	Now    func() time.Time
}

func (o *Ops) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now().UTC()
}

// CheckRoutes refuses a rule whose routes name a channel that does not
// exist.
func (o *Ops) CheckRoutes(r engine.Rule) error {
	if o.KnownChannel == nil {
		return nil
	}
	for _, id := range r.Routes.ChannelIDs() {
		if !o.KnownChannel(id) {
			return fmt.Errorf("routes: no channel %q in the config", id)
		}
	}
	return nil
}

// NewRule is the rule a create call starts from: switched on, as the API
// has always done, then the body's fields on top.
func NewRule() engine.Rule { return engine.Rule{Enabled: true} }

// DecodeRule reads a rule body strictly: an unknown field is an error.
func DecodeRule(raw []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(into)
}

// Create validates and stores a new rule.
func (o *Ops) Create(rule engine.Rule) (engine.Rule, error) {
	rule.ID = 0
	if err := o.CheckRoutes(rule); err != nil {
		return engine.Rule{}, errors.Join(engine.ErrInvalid, err)
	}
	return o.Engine.CreateRule(rule)
}

// Patch changes the fields named in patch (a JSON object) and stores the
// result. A change of mutedUntil sets mutedBy to actor, whatever the patch
// says. The triage actor is refused a patch that mutes or disables the rule.
func (o *Ops) Patch(id int64, patch json.RawMessage, actor string) (engine.Rule, error) {
	var stored engine.Rule
	saved, err := o.Engine.PatchRuleBy(id, actor, func(cur *engine.Rule) error {
		// A deep copy of the rule as stored, before the patch decodes into it.
		if raw, err := json.Marshal(cur); err == nil {
			json.Unmarshal(raw, &stored)
		}
		wasEnabled := cur.Enabled
		var before *time.Time
		if cur.MutedUntil != nil {
			t := *cur.MutedUntil
			before = &t
		}
		if err := DecodeRule(patch, cur); err != nil { // only the sent fields change
			return err
		}
		if actorpkg.IsTriage(actor) {
			if !sameTime(before, cur.MutedUntil) && cur.MutedUntil != nil {
				return errors.New("triage does not mute rules")
			}
			if wasEnabled && !cur.Enabled {
				return errors.New("triage does not disable rules")
			}
			if !reflect.DeepEqual(stored.Routes, cur.Routes) || stored.Digest != cur.Digest {
				return errors.New("triage does not change rule routing")
			}
			if cur.Gate != stored.Gate && !(cur.Gate == "" && stored.Gate == engine.GateAI) {
				return errors.New("triage does not change the rule's gate mode")
			}
		}
		if !sameTime(before, cur.MutedUntil) && cur.MutedUntil != nil {
			if cur.MutedBy = actor; cur.MutedBy == "" {
				cur.MutedBy = "me"
			}
		}
		return o.CheckRoutes(*cur)
	})
	if err != nil {
		return saved, err
	}
	o.Engine.AnnounceRuleChange(stored, saved, actor)
	return saved, nil
}

// overrideBody is what PUT /api/rules/{id}/overrides/{node} takes.
type overrideBody struct {
	Key      string `json:"key"`
	Raise    string `json:"raise"`
	RaiseFor string `json:"raiseFor"`
	Clear    string `json:"clear"`
	ClearFor string `json:"clearFor"`
	Worse    string `json:"worse"`
	WorseFor string `json:"worseFor"`
}

// SetOverride stores the limits in body (a JSON object, unknown fields
// refused) as the own limits of node on rule ruleID. actor and source say
// who set them and through which door ("web", "mcp", "triage").
func (o *Ops) SetOverride(ruleID int64, node string, body json.RawMessage, actor, source string) (engine.Rule, error) {
	var b overrideBody
	if err := DecodeRule(body, &b); err != nil {
		return engine.Rule{}, errors.Join(engine.ErrInvalid, fmt.Errorf("body: %w", err))
	}
	if b.Raise == "" && b.RaiseFor == "" && b.Clear == "" && b.ClearFor == "" && b.Worse == "" && b.WorseFor == "" {
		return engine.Rule{}, errors.Join(engine.ErrInvalid, errors.New("an override sets at least one limit or duration"))
	}
	if actor == "" {
		actor = "me"
	}
	return o.Engine.SetOverride(ruleID, engine.Override{
		Node: node, Key: b.Key,
		Raise: b.Raise, RaiseFor: b.RaiseFor, Clear: b.Clear, ClearFor: b.ClearFor, Worse: b.Worse, WorseFor: b.WorseFor,
		SetBy: actor, Source: source,
	})
}

// RemoveOverride removes the own limits of node (and item key) on rule
// ruleID. engine.ErrNotFound when there are none.
func (o *Ops) RemoveOverride(ruleID int64, node, key, actor string) (engine.Rule, error) {
	if actor == "" {
		actor = "me"
	}
	return o.Engine.RemoveOverride(ruleID, node, key, actor)
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// Delete removes a rule; its open issues close.
func (o *Ops) Delete(id int64, actor string) error { return o.Engine.DeleteRuleBy(id, actor) }

// TestRequest is what a rule test takes. For a stored rule, the fields Rule
// carries go over the stored ones (as in the check); for a draft without an
// id, Rule is the whole rule.
type TestRequest struct {
	Rule *engine.Rule `json:"rule"`
	Days int          `json:"days"`
	// Source forces one source; "" or "auto" asks them in the configured
	// order.
	Source string `json:"source"`
	// Override is a draft override of the tested rule, put in place of the
	// stored one of its node and key; RemoveOverrides drops overrides the
	// draft leaves out. Both give the same draft as the check builds.
	Override        *engine.Override `json:"override"`
	RemoveOverrides []OverrideKey    `json:"removeOverrides"`

	// rawRule is the rule object as sent, so that only its fields go over
	// the stored rule.
	rawRule json.RawMessage
}

// SetRule reads the rule object of a request strictly and keeps it as sent.
func (r *TestRequest) SetRule(raw json.RawMessage) error {
	var rule engine.Rule
	if err := DecodeRule(raw, &rule); err != nil {
		return errors.Join(engine.ErrInvalid, fmt.Errorf("rule: %w", err))
	}
	r.Rule, r.rawRule = &rule, raw
	return nil
}

// UnmarshalJSON reads the request strictly and keeps the rule as sent.
func (r *TestRequest) UnmarshalJSON(b []byte) error {
	var in struct {
		Rule            json.RawMessage  `json:"rule"`
		Days            int              `json:"days"`
		Source          string           `json:"source"`
		Override        *engine.Override `json:"override"`
		RemoveOverrides []OverrideKey    `json:"removeOverrides"`
	}
	if err := DecodeRule(b, &in); err != nil {
		return errors.Join(engine.ErrInvalid, fmt.Errorf("body: %w", err))
	}
	*r = TestRequest{Days: in.Days, Source: in.Source, Override: in.Override, RemoveOverrides: in.RemoveOverrides}
	if len(in.Rule) > 0 && string(in.Rule) != "null" {
		return r.SetRule(in.Rule)
	}
	return nil
}

// Normalize fills the default span and checks it.
func (r *TestRequest) Normalize() error {
	if r.Days == 0 {
		r.Days = 7
	}
	if r.Days < 1 || r.Days > MaxTestDays {
		return errors.Join(engine.ErrInvalid, errors.New("days: from 1 to 14"))
	}
	return nil
}

// TestStored tests the stored rule id, or req.Rule in its place.
func (o *Ops) TestStored(ctx context.Context, id int64, req TestRequest) (ruletest.Result, error) {
	if !o.Tester.Available() {
		return ruletest.Result{}, ErrNoTests
	}
	if err := req.Normalize(); err != nil {
		return ruletest.Result{}, err
	}
	rules, err := o.Engine.Rules()
	if err != nil {
		return ruletest.Result{}, err
	}
	var stored engine.Rule
	found := false
	for _, x := range rules {
		if x.ID == id {
			stored, found = x, true
		}
	}
	if !found {
		return ruletest.Result{}, engine.ErrNotFound
	}
	rule := stored
	if req.Rule != nil {
		if len(req.rawRule) > 0 {
			if err := DecodeRule(req.rawRule, &rule); err != nil {
				return ruletest.Result{}, errors.Join(engine.ErrInvalid, fmt.Errorf("rule: %w", err))
			}
		} else {
			rule = *req.Rule
		}
		// Overrides change only through override and removeOverrides.
		rule.Overrides = stored.Overrides
		rule.ID = id
		if err := o.refuseBrokenOverrides(id, rule, req.Override, req.RemoveOverrides); err != nil {
			return ruletest.Result{}, err
		}
	}
	rule.ID = id
	if rule, err = o.withDraftOverrides(rule, req.Override, req.RemoveOverrides); err != nil {
		return ruletest.Result{}, err
	}
	return o.run(ctx, rule, req)
}

// TestDraft tests a rule that is not saved yet; req.Rule must carry it.
func (o *Ops) TestDraft(ctx context.Context, req TestRequest) (ruletest.Result, error) {
	if !o.Tester.Available() {
		return ruletest.Result{}, ErrNoTests
	}
	if err := req.Normalize(); err != nil {
		return ruletest.Result{}, err
	}
	if req.Rule == nil {
		return ruletest.Result{}, errors.Join(engine.ErrInvalid, errors.New("rule: the body must carry the rule to test"))
	}
	rule := *req.Rule
	rule.ID = 0
	rule, err := o.withDraftOverrides(rule, req.Override, req.RemoveOverrides)
	if err != nil {
		return ruletest.Result{}, err
	}
	return o.run(ctx, rule, req)
}

// testSlots bounds how many tests run at once; each one replays a week of
// values through its own engine.
var testSlots = make(chan struct{}, 2)

func (o *Ops) run(ctx context.Context, rule engine.Rule, req TestRequest) (ruletest.Result, error) {
	if strings.TrimSpace(rule.Name) == "" {
		rule.Name = "Rule under test" // a draft may have no name yet
	}
	select {
	case testSlots <- struct{}{}:
		defer func() { <-testSlots }()
	default:
		return ruletest.Result{}, ErrBusy
	}
	now := o.now()
	ctx, cancel := context.WithTimeout(ctx, TestTimeout)
	defer cancel()
	res, err := o.Tester.Run(ctx, rule, now.Add(-time.Duration(req.Days)*24*time.Hour), now, req.Source)
	if errors.Is(err, ruletest.ErrUnsupported) {
		return ruletest.Result{}, errors.Join(engine.ErrInvalid, err)
	}
	return res, err
}
