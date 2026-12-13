package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/homeassistant"
	"github.com/giovi321/panopticon/internal/integrations/openobserve"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// openobserveType is the type id of the OpenObserve integration.
const openobserveType = openobserve.ID

// historyMigratedKey is the meta key set once the old history.home_assistant.*
// and history.openobserve.* keys have been moved into integration instances
// (or bound to existing ones): from then on the old keys are ignored.
const historyMigratedKey = "history_keys_migrated"

// historyNotice is shown while the old keys still drive a history source.
const historyNotice = "History sources still come from the history settings of the config file. Set PANOPTICON_SECRETS_KEY and restart to move them into Settings > Integrations, or add them there by hand."

// historySourcesKey is the setting that orders the history sources.
const historySourcesKey = "history.sources"

// historyTypes maps the type names history.sources still accepts to the
// integration type each stands for.
var historyTypes = map[string]string{history.SourceHA: homeassistant.ID, history.SourceO2: openobserveType}

// historyMigration is what the start learned about the old history keys.
type historyMigration struct {
	// LegacyHA and LegacyO2 are set while the old keys still drive that
	// source (served under its type name).
	LegacyHA, LegacyO2 bool
	// Notice is shown with the history sources.
	Notice string
	// Bound maps a type name to the instance the old keys were moved into
	// or bound to.
	Bound map[string]string
	// Rewrote is set when history.sources was stored again in the database.
	Rewrote bool
}

// settingsWriter stores setting rows.
type settingsWriter interface {
	PutConfig(rows []store.SettingRow, lists []store.ListPut, actor, via string) error
}

// deprecatedHistoryKeys are the old history source keys, in registry order.
func deprecatedHistoryKeys() []string {
	var out []string
	for _, k := range settings.Registry() {
		if k.Deprecated && (strings.HasPrefix(k.Path, "history.home_assistant.") || strings.HasPrefix(k.Path, "history.openobserve.")) {
			out = append(out, k.Path)
		}
	}
	return out
}

// historyLegacyKeys lists the old history keys set in the file, the
// environment or the database, and history.sources when the file sets it
// with a type name while an instance of that type exists (Settings asks the
// user to name the instance).
func historyLegacyKeys(eff *settings.Effective, im *integrations.Manager) []history.LegacyKey {
	out := []history.LegacyKey{}
	for _, p := range deprecatedHistoryKeys() {
		switch src := eff.Values[p].Source; src {
		case "file", "env", "db":
			out = append(out, history.LegacyKey{Key: p, Source: src})
		}
	}
	if eff.Values[historySourcesKey].Source == "file" && im != nil {
		for _, n := range eff.Config.History.Sources {
			if t, ok := historyTypes[n]; ok && len(im.RecordsOf(t)) > 0 {
				out = append(out, history.LegacyKey{Key: historySourcesKey, Source: "file"})
				break
			}
		}
	}
	return out
}

// sameURL compares two addresses by scheme, host and port (the default
// port of the scheme when none is given) and path, a trailing slash
// ignored.
func sameURL(a, b string) bool {
	ua, err1 := url.Parse(strings.TrimSpace(a))
	ub, err2 := url.Parse(strings.TrimSpace(b))
	if err1 != nil || err2 != nil {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if strings.EqualFold(u.Scheme, "https") {
			return "443"
		}
		return "80"
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Hostname(), ub.Hostname()) && port(ua) == port(ub) &&
		strings.TrimRight(ua.Path, "/") == strings.TrimRight(ub.Path, "/")
}

// freeInstanceID is base, or base-2, base-3, ... when taken.
func freeInstanceID(im *integrations.Manager, base string) string {
	id := base
	for i := 2; ; i++ {
		if _, err := im.Get(id); err != nil {
			return id
		}
		id = base + "-" + strconv.Itoa(i)
	}
}

// numberedInstanceID is prefix1, or prefix2, prefix3, ... when taken.
func numberedInstanceID(im *integrations.Manager, prefix string) string {
	for i := 1; ; i++ {
		id := prefix + strconv.Itoa(i)
		if _, err := im.Get(id); err != nil {
			return id
		}
	}
}

// historyMove is one old source to move: the instance it would become.
type historyMove struct {
	name       string // type name in history.sources
	typeID     string
	label      string
	id         string
	cfg        integrations.Config
	secrets    map[string]string // config field -> value to seal
	needSecret bool
}

// migrateHistory moves the old history sources (history.home_assistant.*,
// history.openobserve.*) into integration instances, once: an existing
// instance with the same address is bound, else one is created with the
// secrets sealed. Without PANOPTICON_SECRETS_KEY, when a secret would have
// to be stored, nothing is created and the old sources keep working under
// their type names, with a notice. Then history.sources is stored in the
// database with the type names replaced by the bound ids, unless the file
// sets it. Secrets are never logged.
func migrateHistory(eff settings.Effective, im *integrations.Manager, sealed integrations.SealedStore, guard *integrations.Guard,
	meta metaStore, db settingsWriter, log *slog.Logger) historyMigration {
	mig := historyMigration{Bound: map[string]string{}}
	done := false
	if meta != nil {
		var err error
		if done, err = meta.MetaDone(historyMigratedKey); err != nil {
			log.Warn("history migration marker not read", "err", err)
		}
	}
	if done {
		if keys := historyLegacyKeys(&eff, nil); len(keys) > 0 {
			names := make([]string, len(keys))
			for i, k := range keys {
				names[i] = k.Key + " (" + k.Source + ")"
			}
			log.Info("old history settings ignored: history sources are integrations now; delete history.home_assistant and history.openobserve from the config file and clear the stored values",
				"keys", names)
		}
		return mig
	}
	h := eff.Config.History
	var moves []historyMove
	if h.HomeAssistant.URL != "" {
		if id := boundInstance(im, homeassistant.ID, func(c integrations.Config) bool {
			return sameURL(c.String("url"), h.HomeAssistant.URL)
		}, log); id != "" {
			mig.Bound[history.SourceHA] = id
		} else {
			moves = append(moves, haMove(im, h.HomeAssistant, guard, log))
		}
	}
	if o := h.OpenObserve; o.URL != "" {
		org := orText(o.Org, "default")
		if id := boundInstance(im, openobserveType, func(c integrations.Config) bool {
			return sameURL(c.String(openobserve.FURL), o.URL) && orText(c.String(openobserve.FOrg), openobserve.DefaultOrg) == org
		}, log); id != "" {
			mig.Bound[history.SourceO2] = id
		} else {
			moves = append(moves, o2Move(im, o, guard, log))
		}
	}
	if len(moves) == 0 && len(mig.Bound) == 0 {
		return mig
	}
	sealOn := sealed != nil && sealed.Available()
	blocked := false
	for _, mv := range moves {
		if mv.needSecret && !sealOn {
			blocked = true
		}
	}
	if blocked {
		for _, mv := range moves {
			mig.setLegacy(mv.name)
		}
		mig.Notice = historyNotice
		log.Warn("history sources kept on the old settings: storing their secrets needs " + sealing.KeyEnv)
	} else {
		for _, mv := range moves {
			if err := createMove(im, sealed, mv, log); err != nil {
				mig.setLegacy(mv.name)
				mig.Notice = "The " + mv.label + " history source of the config file could not be moved into Settings > Integrations (" + err.Error() + "); it still runs from the config file. Add it there by hand."
				continue
			}
			mig.Bound[mv.name] = mv.id
		}
	}
	for name, id := range mig.Bound {
		log.Info("history source bound to an integration: delete the old history settings from the config file", "source", name, "id", id)
	}
	mig.Rewrote = rebindSources(eff, mig.Bound, im, db, log)
	if !mig.LegacyHA && !mig.LegacyO2 && meta != nil {
		if err := meta.SetMeta(historyMigratedKey, "1"); err != nil {
			log.Warn("history migration marker not stored", "err", err)
		}
	}
	return mig
}

func (m *historyMigration) setLegacy(name string) {
	switch name {
	case history.SourceHA:
		m.LegacyHA = true
	case history.SourceO2:
		m.LegacyO2 = true
	}
}

// boundInstance is the first enabled instance of the type (by id) that
// match accepts. When only a switched-off instance matches it is bound too,
// with a warning: its history needs it switched on. "" when none matches.
func boundInstance(im *integrations.Manager, typeID string, match func(integrations.Config) bool, log *slog.Logger) string {
	off := ""
	for _, r := range im.RecordsOf(typeID) {
		if !match(r.Config) {
			continue
		}
		if r.Enabled {
			return r.ID
		}
		if off == "" {
			off = r.ID
		}
	}
	if off != "" && log != nil {
		log.Warn("history source bound to a switched-off integration: switch it on in Settings > Integrations for history to work", "id", off)
	}
	return off
}

// haMove is the home_assistant instance the old keys describe. It picks no
// entities: nothing comes in as items until the user picks some, and the
// recorder serves history for agent items without a pick.
func haMove(im *integrations.Manager, c config.HomeAssistantHistory, guard *integrations.Guard, log *slog.Logger) historyMove {
	id := freeInstanceID(im, "home-assistant")
	mv := historyMove{name: history.SourceHA, typeID: homeassistant.ID, label: "Home Assistant", id: id,
		cfg: integrations.Config{"url": c.URL, "token": "secret:" + integrations.SealedPrefix(id) + "token"}, secrets: map[string]string{}}
	if c.Token != "" {
		mv.secrets["token"] = c.Token
		mv.needSecret = true
	} else {
		log.Warn("home assistant history source moved without a token: the variable is not set; enter the token in Settings > Integrations",
			"variable", c.TokenEnv)
	}
	if nets := refusedBrokerNets(c.URL, guard); len(nets) > 0 {
		mv.cfg[integrations.FieldAllowNetworks] = nets
		log.Info("home assistant address added to the instance's allow_networks so the moved history source keeps working", "networks", nets)
	}
	return mv
}

// o2Move is the openobserve instance the old keys describe.
func o2Move(im *integrations.Manager, o config.OpenObserveHistory, guard *integrations.Guard, log *slog.Logger) historyMove {
	// Not "openobserve": in history.sources that is the type name, which
	// means every OpenObserve instance, so the binding would not name this
	// one.
	id := numberedInstanceID(im, "openobserve-")
	m := make([]history.O2Map, len(o.Map))
	for i, e := range o.Map {
		m[i] = history.O2Map{Key: e.Key, Query: e.Query}
	}
	cfg := integrations.Config{openobserve.FURL: o.URL, openobserve.FOrg: orText(o.Org, openobserve.DefaultOrg), openobserve.FMap: openobserve.MapConfig(m)}
	if o.Stream != "" {
		cfg[openobserve.FStream] = o.Stream
	}
	if o.Step.Duration > 0 {
		cfg[openobserve.FStep] = o.Step.Duration.String()
	}
	if o.Timeout.Duration > 0 {
		cfg[openobserve.FTimeout] = o.Timeout.Duration.String()
	}
	mv := historyMove{name: history.SourceO2, typeID: openobserveType, label: "OpenObserve", id: id, cfg: cfg, secrets: map[string]string{}}
	field, value, variable := openobserve.FPassword, o.Password, o.PasswordEnv
	if o.TokenEnv != "" {
		field, value, variable = openobserve.FToken, o.Token, o.TokenEnv
	} else {
		cfg[openobserve.FUser] = o.User
	}
	cfg[field] = "secret:" + integrations.SealedPrefix(id) + field
	if value != "" {
		mv.secrets[field] = value
		mv.needSecret = true
	} else {
		log.Warn("openobserve history source moved without its "+field+": the variable is not set; enter it in Settings > Integrations",
			"variable", variable)
	}
	if nets := refusedBrokerNets(o.URL, guard); len(nets) > 0 {
		cfg[integrations.FieldAllowNetworks] = nets
		log.Info("openobserve address added to the instance's allow_networks so the moved history source keeps working", "networks", nets)
	}
	return mv
}

// createMove seals the move's secrets and creates its instance; on failure
// the sealed secrets are deleted again. The error never holds a secret.
func createMove(im *integrations.Manager, sealed integrations.SealedStore, mv historyMove, log *slog.Logger) error {
	var stored []string
	undo := func() {
		for _, n := range stored {
			_ = sealed.Delete(n, "migration")
		}
	}
	for field, v := range mv.secrets {
		name := integrations.SealedPrefix(mv.id) + field
		if err := sealed.Put(name, v, "migration"); err != nil {
			undo()
			log.Warn(mv.label+" history source kept on the old settings: its secret could not be stored", "err", redactAll(err.Error(), mv.secrets))
			return errors.New("its secret could not be stored")
		}
		stored = append(stored, name)
	}
	if _, err := im.Create(integrations.Input{ID: mv.id, Type: mv.typeID, Name: mv.label, Config: mv.cfg}, "migration"); err != nil {
		undo()
		msg := redactAll(err.Error(), mv.secrets)
		log.Warn(mv.label+" history source kept on the old settings: it could not become an integration", "err", msg)
		return errors.New(msg)
	}
	log.Info(mv.label+" history source moved into the integrations", "id", mv.id)
	return nil
}

func redactAll(s string, secrets map[string]string) string {
	for _, v := range secrets {
		s = redactValue(s, v)
	}
	return s
}

// rebindSources stores history.sources again with each type name replaced
// by the instances that served the group: the enabled instances of that
// type by id, then the bound or created one (duplicates removed), when the
// list comes from the default or the database. Set in the file (or the environment) it is left alone: the type
// names still work, and the overview lists it. It reports whether it
// stored the list.
func rebindSources(eff settings.Effective, bound map[string]string, im *integrations.Manager, db settingsWriter, log *slog.Logger) bool {
	if len(bound) == 0 || db == nil {
		return false
	}
	switch eff.Values[historySourcesKey].Source {
	case "default", "db", "":
	default:
		return false
	}
	var out []string
	changed := false
	for _, n := range eff.Config.History.Sources {
		id, ok := bound[n]
		if !ok {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
			continue
		}
		changed = true
		var names []string
		if im != nil {
			for _, r := range im.RecordsOf(historyTypes[n]) {
				if r.Enabled {
					names = append(names, r.ID)
				}
			}
		}
		for _, name := range append(names, id) {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	if !changed {
		return false
	}
	raw, _ := json.Marshal(out)
	if err := db.PutConfig([]store.SettingRow{{Key: historySourcesKey, Value: raw}}, nil, "migration", "import"); err != nil {
		log.Warn("history.sources not stored with the integration ids; the type names still work", "err", err)
		return false
	}
	log.Info("history.sources now names the integrations", "sources", out)
	return true
}

// instanceSource is the history source of one integration instance, named
// by its id. The instance is looked up per request, so one added, switched
// on or off, changed or deleted in Settings counts at once.
type instanceSource struct {
	id   string
	im   *integrations.Manager
	disc *history.Discovery
}

func (s instanceSource) Name() string { return s.id }

// Available reports whether the instance serves history now.
func (s instanceSource) Available() bool {
	if s.im == nil {
		return false
	}
	h, _ := s.im.HistoryOf(s.id)
	return h != nil
}

// Label is the instance's name and id.
func (s instanceSource) Label() string {
	if s.im == nil {
		return s.id
	}
	v, err := s.im.Get(s.id)
	if err != nil || v.Name == "" || v.Name == s.id {
		return s.id
	}
	return v.Name + " (" + s.id + ")"
}

func (s instanceSource) Fetch(ctx context.Context, items []history.ItemRef, from, to time.Time) (map[string]history.Series, map[string]string, error) {
	if s.im == nil {
		return nil, nil, errors.New("is not an integration")
	}
	h, why := s.im.HistoryOf(s.id)
	if h == nil {
		return nil, nil, errors.New(why)
	}
	return intHistory{h: h, disc: s.disc}.Fetch(ctx, items, from, to)
}

// historyBuilder builds the history sources of the rule tests and charts.
type historyBuilder struct {
	db   *store.Store
	now  func() time.Time
	disc *history.Discovery
	im   *integrations.Manager
	mig  historyMigration
	log  *slog.Logger
}

// build returns the sources in the order of c.Sources. An instance id is
// always built, served while the instance serves history; a type name is
// the group of the enabled instances of that type, and in legacy mode the
// old source after them; own is built when its retention is above 0.
func (b historyBuilder) build(c config.History) []history.Source {
	var out []history.Source
	for _, name := range c.Sources {
		switch name {
		case history.SourceOwn:
			if c.Retention != nil && c.Retention.Duration > 0 {
				out = append(out, &history.Own{R: b.db, SampleEvery: c.SampleEvery.Duration})
			}
		case history.SourceHA, history.SourceO2:
			out = append(out, b.group(name, c))
		default:
			out = append(out, instanceSource{id: name, im: b.im, disc: b.disc})
		}
	}
	return out
}

// group is the source of a type name.
func (b historyBuilder) group(name string, c config.History) *history.Group {
	var legacy history.Source
	switch {
	case name == history.SourceHA && b.mig.LegacyHA && c.HomeAssistant.URL != "":
		h := c.HomeAssistant
		src, err := history.NewHA(history.HAConfig{URL: h.URL, Token: h.Token, Timeout: h.Timeout.Duration,
			RegistryRefresh: h.RegistryRefresh.Duration, Discovery: b.disc}, b.now)
		if err != nil {
			b.log.Warn("old home assistant history source not built", "err", err)
		} else {
			legacy = src
		}
	case name == history.SourceO2 && b.mig.LegacyO2 && c.OpenObserve.URL != "":
		o := c.OpenObserve
		m := make([]history.O2Map, len(o.Map))
		for i, e := range o.Map {
			m[i] = history.O2Map{Key: e.Key, Query: e.Query}
		}
		src, err := history.NewO2(history.O2Config{URL: o.URL, Org: o.Org, Stream: o.Stream, User: o.User,
			Password: o.Password, Token: o.Token, Step: o.Step.Duration, Timeout: o.Timeout.Duration, Map: m})
		if err != nil {
			b.log.Warn("old openobserve history source not built", "err", redactAll(err.Error(), map[string]string{"p": o.Password, "t": o.Token}))
		} else {
			legacy = src
		}
	}
	typeID, im, disc := historyTypes[name], b.im, b.disc
	return &history.Group{SourceName: name, Parts: func() []history.Source {
		var parts []history.Source
		if im != nil {
			for _, h := range im.Histories(typeID) {
				parts = append(parts, intHistory{h: h, disc: disc, name: name})
			}
		}
		if legacy != nil {
			parts = append(parts, legacy)
		}
		return parts
	}}
}

// historyOverview is what GET /api/history/sources serves next to the
// order: computed per request from the live settings and instances.
func historyOverview(eff *settings.Effective, im *integrations.Manager, fetch *history.Fetcher, mig historyMigration) history.Overview {
	ov := history.Overview{Labels: map[string]string{}, Configured: append([]string{}, eff.Config.History.Sources...),
		Missing: []history.Missing{}, Candidates: []history.Candidate{}, LegacyKeys: []history.LegacyKey{}, Notice: mig.Notice}
	// The old keys still drive a source while it is in legacy mode: they are
	// not to be deleted yet.
	for _, k := range historyLegacyKeys(eff, im) {
		if mig.LegacyHA && strings.HasPrefix(k.Key, "history.home_assistant.") || mig.LegacyO2 && strings.HasPrefix(k.Key, "history.openobserve.") {
			continue
		}
		ov.LegacyKeys = append(ov.LegacyKeys, k)
	}
	if im != nil {
		for _, v := range im.List() {
			t, ok := integrations.Lookup(v.Type)
			if !ok || !integrations.ServesHistory(t) {
				continue
			}
			ov.Candidates = append(ov.Candidates, history.Candidate{ID: v.ID, Name: v.Name, Type: v.Type, TypeName: v.TypeName, Enabled: v.Enabled})
			ov.Labels[v.ID] = instanceSource{id: v.ID, im: im}.Label()
		}
	}
	for _, n := range ov.Configured {
		ov.Labels[n] = fetch.Label(n)
		why := ""
		switch n {
		case history.SourceOwn:
			if r := eff.Config.History.Retention; r == nil || r.Duration <= 0 {
				why = "is switched off (retention 0s)"
			}
		case history.SourceHA, history.SourceO2:
			if !fetch.Has(n) {
				why = "has no enabled integration that serves history"
			}
		default:
			if im == nil {
				why = "is not an integration"
			} else if _, w := im.HistoryOf(n); w != "" {
				why = w
			}
		}
		if why != "" {
			ov.Missing = append(ov.Missing, history.Missing{ID: n, Why: why})
		}
	}
	return ov
}
