package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/triage"
)

// taskLists reads the saved target list of each AI task.
type taskLists interface {
	TaskTargets() (map[string][]string, error)
}

// aiDeps is what the targets are built from.
type aiDeps struct {
	Guard *integrations.Guard
	Tools ai.ToolSet
	// MQ gives the connection of an MQTT broker by integration id (empty is
	// the default broker), resolved at every use.
	MQ   func(broker string) triage.PubSub
	Open settings.Opener
	Log  *slog.Logger
}

func (d aiDeps) resolver(secretsDir string) ai.KeyResolver {
	return ai.KeyResolver{
		SecretsDir: secretsDir,
		Stored: func(name string) (ai.Secret, error) {
			if d.Open == nil {
				return nil, fmt.Errorf("secret:%s: stored secrets are not available", name)
			}
			v, found, err := d.Open(name)
			if err != nil {
				return nil, fmt.Errorf("secret:%s cannot be read: %w", name, err)
			}
			if !found {
				return nil, fmt.Errorf("secret:%s is not stored", name)
			}
			return ai.Text(v), nil
		},
		ReadFile: func(p string) ([]byte, error) {
			if !filepath.IsAbs(p) && secretsDir != "" {
				p = filepath.Join(secretsDir, p)
			}
			return os.ReadFile(p)
		},
	}
}

// buildRouting builds the targets of cfg.AI.Targets that are enabled and the
// task lists. A target that cannot be built (a key that cannot be read, a
// missing broker) is logged and left out, so the others still run. The task
// list is the saved one; without it the order of the old triage block, then
// the other enabled targets in list order.
func buildRouting(cfg config.Config, lists taskLists, d aiDeps) (ai.Routing, error) {
	var rt ai.Routing
	keys := d.resolver(cfg.Integrations.SecretsDir)
	var enabled []string
	for _, t := range cfg.AI.Targets {
		if !t.Enabled {
			continue
		}
		tc := ai.FromFile(t, t.ManagedBy)
		tgt, err := buildTarget(tc, keys, d, cfg.Integrations.SecretsDir)
		if err != nil {
			d.Log.Error("AI target left out", "target", t.ID, "err", err)
			continue
		}
		rt.Targets = append(rt.Targets, ai.Entry{Target: tgt, Cfg: tc})
		enabled = append(enabled, t.ID)
	}
	saved, err := lists.TaskTargets()
	if err != nil {
		return ai.Routing{}, fmt.Errorf("read the task lists: %w", err)
	}
	rt.Tasks = map[string][]string{}
	for task, ids := range saved {
		rt.Tasks[task] = ids
	}
	if len(rt.Tasks[ai.TaskTriage]) == 0 {
		rt.Tasks[ai.TaskTriage] = triageOrder(cfg.Triage, enabled)
	}
	warnOutsideAllow(cfg, d)
	return rt, nil
}

// triageOrder is the order of the triage task when no list is saved: the old
// triage.order, then the other enabled targets in list order. A target of the
// old block that triage.order leaves out does not run, as before.
func triageOrder(tc config.Triage, enabled []string) []string {
	targets, legacy := ai.FromLegacy(tc)
	old := map[string]bool{}
	for _, t := range targets {
		old[t.ID] = true
	}
	listed := map[string]bool{}
	order := []string{}
	for _, id := range legacy[ai.TaskTriage] {
		listed[id] = true
		order = append(order, id)
	}
	for _, id := range enabled {
		if listed[id] || old[id] {
			continue
		}
		listed[id] = true
		order = append(order, id)
	}
	return order
}

// outsideAllowWarned holds the (target, host) pairs already warned about, so
// a routing rebuild does not repeat a warning; a pair is dropped once its
// check passes, so a later regression warns again.
var outsideAllowWarned = struct {
	sync.Mutex
	seen map[string]bool
}{seen: map[string]bool{}}

// outsideAllowBudget bounds the time all the lookups of one pass may take, so
// an unreachable resolver cannot hold a routing rebuild for long.
const outsideAllowBudget = 5 * time.Second

// warnOutsideAllow logs, once for each enabled target of the base config
// (or the old triage block) and each host it connects to, the
// host when network.allow does not let it through, naming the entry to add.
// Such a target is refused when it runs, like a saved one. All the lookups of
// a pass share one time budget; a host not checked in time is checked at the
// next rebuild.
func warnOutsideAllow(cfg config.Config, d aiDeps) {
	if d.Guard == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), outsideAllowBudget)
	defer cancel()
	for _, t := range cfg.AI.Targets {
		if !t.Enabled || t.ManagedBy != ai.ManagedBase {
			continue
		}
		host := targetHost(t)
		if host == "" || ctx.Err() != nil {
			continue
		}
		key := t.ID + "\x00" + host
		err := d.Guard.CheckHost(ctx, host)
		outsideAllowWarned.Lock()
		switch {
		case errors.Is(err, integrations.ErrRefused):
			first := !outsideAllowWarned.seen[key]
			outsideAllowWarned.seen[key] = true
			outsideAllowWarned.Unlock()
			if first {
				d.Log.Warn("AI target host is outside network.allow; the target is refused until the host is added",
					"target", t.ID, "host", host, "add_to", "network.allow")
			}
			continue
		case err == nil:
			delete(outsideAllowWarned.seen, key)
		}
		outsideAllowWarned.Unlock()
	}
}

// targetHost is the host name an API or webhook target connects to.
func targetHost(t config.AITarget) string {
	raw := ""
	switch {
	case t.API != nil:
		raw = t.API.Endpoint
		if raw == "" {
			return ai.ProviderHost(t.Type)
		}
	case t.Webhook != nil:
		raw = t.Webhook.URL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func buildTarget(tc ai.TargetConfig, keys ai.KeyResolver, d aiDeps, secretsDir string) (ai.Target, error) {
	// A target saved in Settings follows the rules of the integrations'
	// secret references; one of the base config (or the old triage block)
	// may name any variable or path.
	if tc.ManagedBy == ai.ManagedBase {
		keys = keys.Trusting()
	}
	resolve := func(ref string) (ai.Secret, error) { return keys.Resolve(settings.ReadableRef(ref)) }
	switch tc.Type {
	case ai.TypeSSHAgent:
		s := tc.SSH
		if s == nil {
			return nil, errors.New("no ssh section")
		}
		key, err := resolve(s.KeyRef)
		if err != nil || key == nil {
			return nil, fmt.Errorf("key: %v", errOr(err, "no key is set"))
		}
		known := ""
		if p := strings.TrimSpace(s.PinnedHostKey); ai.PinnedIsPath(p) {
			// The pinned host key may name a file, as the known_hosts key of
			// the old triage block did. It is read like a key file, with the
			// same rules for a saved target.
			ref := p
			if !strings.HasPrefix(ref, "file:") {
				ref = "file:" + ref
			}
			kh, err := keys.Resolve(ref)
			if err != nil {
				return nil, fmt.Errorf("pinned host key: %w", err)
			}
			text := kh.Reveal()
			s = &ai.SSHConfig{}
			*s = *tc.SSH
			tc.SSH = s
			if path := strings.TrimPrefix(ref, "file:"); tc.ManagedBy == ai.ManagedBase && ai.IsKnownHostsText(text) {
				// A known_hosts file of the operator's own is checked as the
				// old block checked it: host names, [host]:port, hashed
				// entries and @revoked.
				if !filepath.IsAbs(path) && secretsDir != "" {
					path = filepath.Join(secretsDir, path)
				}
				known, s.PinnedHostKey = path, ""
			} else {
				// A bare public key names no host, and a saved target's file
				// is read only through the integrations folder: every key in
				// it is trusted for this target.
				if err := ai.CheckPinned(text); err != nil {
					return nil, fmt.Errorf("pinned host key: %s holds neither known_hosts lines nor a public key", ref)
				}
				s.PinnedHostKey = text
			}
		}
		if ref := settings.ReadableRef(s.KnownHostsRef); ref != "" && s.PinnedHostKey == "" && known == "" {
			if p, ok := strings.CutPrefix(ref, "file:"); ok {
				if tc.ManagedBy == ai.ManagedBase {
					if !filepath.IsAbs(p) {
						p = filepath.Join(secretsDir, p)
					}
				} else {
					// A saved row follows the rule of the key reference: a
					// plain file name in the integrations folder.
					if _, err := integrations.ParseSecretRef("file:" + p); err != nil || secretsDir == "" {
						return nil, fmt.Errorf("known hosts: a saved target may only name a file in %s", integrations.SecretsSubdir)
					}
					p = filepath.Join(secretsDir, integrations.SecretsSubdir, p)
				}
				known = p
			} else {
				kh, err := resolve(s.KnownHostsRef)
				if err != nil {
					return nil, fmt.Errorf("known hosts: %w", err)
				}
				tc.SSH = &ai.SSHConfig{}
				*tc.SSH = *s
				tc.SSH.PinnedHostKey = kh.Reveal()
			}
		}
		return ai.NewSSHAgent(tc, key, known)
	case ai.TypeAnthropic, ai.TypeOpenAI, ai.TypeOpenRouter, ai.TypeOllama, ai.TypeOpenAICompatible:
		if tc.API == nil {
			return nil, errors.New("no api section")
		}
		key, err := resolve(tc.API.KeyRef)
		if err != nil {
			return nil, fmt.Errorf("key: %w", err)
		}
		return ai.NewAPITarget(tc, key, d.Guard, ai.WithTools(d.Tools))
	case ai.TypeWebhook:
		if tc.Webhook == nil {
			return nil, errors.New("no webhook section")
		}
		secret := ""
		if tc.Webhook.SecretRef != "" {
			k, err := resolve(tc.Webhook.SecretRef)
			if err != nil {
				return nil, fmt.Errorf("secret: %w", err)
			}
			secret = k.Reveal()
		}
		// One allowlist for integrations and AI targets: the webhook's
		// connections go through the guard too.
		if d.Guard == nil {
			return nil, errors.New("a webhook target needs the network guard")
		}
		wait := tc.Timeout
		if wait <= 0 {
			wait = ai.DefaultRunBound
		}
		client := integrations.SlowHTTPClient(d.Guard.DialFuncExplicit(), integrations.TLSOptions{}, wait)
		client.Timeout = wait
		return triage.AsAITarget(tc.ID, tc.Type, &triage.Webhook{URL: tc.Webhook.URL, Secret: secret, Client: client}), nil
	case ai.TypeMQTT:
		if tc.MQTT == nil {
			return nil, errors.New("no mqtt section")
		}
		if d.MQ == nil {
			return nil, errors.New("mqtt needs an MQTT broker: add one in Settings > Integrations")
		}
		// A saved target is checked when it is saved; a broker deleted since,
		// or named by a file, is reported when the target is built and again
		// at every call.
		if err := brokerref.Check(tc.MQTT.Broker); err != nil && d.Log != nil {
			d.Log.Warn("ai target names a broker that does not exist", "id", tc.ID, "err", err)
		}
		return triage.AsAITarget(tc.ID, tc.Type, &triage.MQTT{Prefix: tc.MQTT.Prefix, Conn: d.MQ(tc.MQTT.Broker)}), nil
	}
	return nil, fmt.Errorf("unknown type %q", tc.Type)
}

func errOr(err error, msg string) error {
	if err != nil {
		return err
	}
	return errors.New(msg)
}
