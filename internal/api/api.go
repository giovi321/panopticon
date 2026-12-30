// Package api serves the HTTP API and the embedded web UI.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/brokers"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/diskretire"
	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/mcptoken"
	"github.com/giovi321/panopticon/internal/ruletest"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/stacklight"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
	"github.com/giovi321/panopticon/internal/tracker"
	"github.com/giovi321/panopticon/internal/triage"
	"github.com/giovi321/panopticon/internal/webui"
)

type Server struct {
	State   *state.State
	Version string
	// Commit and BuildDate describe the build (GET /api/about); "unknown"
	// when the binary carries neither ldflags nor a VCS stamp.
	Commit    string
	BuildDate string
	// Started is when the server started, for the uptime in /api/about.
	Started time.Time
	// DatabaseSize reports the database file and write-ahead log sizes in
	// bytes; nil leaves them out of /api/about.
	DatabaseSize func() (db, wal int64, err error)
	// NextSnapshot is the next nightly snapshot time after now; nil when
	// snapshots are off.
	NextSnapshot func(now time.Time) time.Time
	Now          func() time.Time
	Ingest       http.Handler
	// MQTT reports the broker connection: nil means MQTT is switched off.
	// Brokers, when set, replaces it: the MQTT broker integrations.
	MQTT    func() bool
	Brokers *brokers.Manager
	Ping    func(context.Context) error
	// Demo serves fixed sample hosts and issues instead of live state.
	Demo bool
	Auth *auth.Authenticator
	// Accounts holds the users, sessions and sign-in events behind /api/users,
	// /api/me and /api/auth/events; nil answers 503 there.
	Accounts *store.Store
	// Engine owns rules and issues; nil serves empty lists.
	Engine *engine.Engine
	// DeleteNode removes a forgotten node from the store.
	DeleteNode func(id string) error
	// Map owns links and manual nodes; nil switches the map endpoints off.
	Map *topo.Map
	// NoteLinkTemplate is vault.note_link; empty leaves noteLink out of the
	// issue JSON.
	NoteLinkTemplate string
	// Outbox owns the channels and deliveries; nil lists no channels.
	Outbox *channels.Outbox
	// Vault reports the vault issue notes: "ok" or "unavailable"; nil
	// when there is no vault channel.
	Vault func() string
	// Reserve reserves a vault issue number for an actor; nil when there is
	// no vault channel (POST /api/issue-numbers answers 503).
	Reserve func(actor string, seen int) (tracker.Reservation, error)
	// NoteFields reads an issue's note fields now; nil when there is no
	// vault channel.
	NoteFields func(issueID int64) (tracker.NoteFields, bool, error)
	// Refresh publishes the refresh command to a node's server-status
	// agent and returns the topic; nil when MQTT is off.
	Refresh func(node string) (string, error)
	// Maint owns the maintenance windows; nil switches the endpoints off.
	Maint *maint.Manager
	// SwitchSender checks an ingest sender's bearer token, which
	// POST /api/maintenance/switch accepts besides a sign-in.
	SwitchSender func(*http.Request) (string, bool)
	// Triage runs the agent triage; nil switches POST .../triage off.
	Triage *triage.Service
	// MCP is the MCP server under /mcp; nil switches it off.
	MCP http.Handler
	// MCPTokens issues and checks the bearer tokens of /mcp; nil switches
	// the tokens and /api/mcp/tokens off.
	MCPTokens *mcptoken.Service
	// Backlog reports the pending deliveries and notices and the creation
	// time of the oldest (zero when none); nil leaves the outbox fields out.
	Backlog func() (int, time.Time, error)
	// GateCounts reports the notification gate's self-metrics at a time; nil
	// leaves the gate metrics out.
	GateCounts func(now time.Time) (channels.GateCounts, error)
	// LastSnapshot reports the last nightly database snapshot: its time and
	// the error of the last attempt, if any. nil leaves the snapshot fields
	// out. main.go wires it to the snapshotter.
	LastSnapshot func() (time.Time, error)
	// SnapshotsOn reports whether snapshots are on now (storage.snapshot.keep
	// above 0), so the hooks above can stay wired while the setting changes;
	// nil means they are on whenever LastSnapshot is set.
	SnapshotsOn func() bool
	// RuleTest replays rules over history (POST /api/rules/{id}/test); nil
	// switches the tests off.
	RuleTest *ruletest.Tester
	// History serves GET /api/history/series from the same sources as the
	// rule tests, in the same order; nil (or no source) answers 503.
	History *history.Fetcher
	// HistoryOverview adds to GET /api/history/sources the configured
	// list, what of it serves nothing and why, the integration instances
	// that can serve history and the old history settings still set; nil
	// leaves those fields empty.
	HistoryOverview func() history.Overview
	// Light computes the stack light towers and holds their settings; nil
	// leaves the towers out and switches /api/stacklight off.
	Light *stacklight.Service
	// Integrations owns the integration instances; nil switches
	// /api/integrations off.
	Integrations *integrations.Manager
	// Dashboards keeps the Status dashboards and their settings; nil
	// switches /api/dashboards off.
	Dashboards DashboardStore
	// Prefs keeps per-user preferences; nil switches /api/prefs off.
	Prefs PrefsStore
	// Folders keeps the folders of the Checks and Rules screens; nil answers
	// 503 under /api/folders.
	Folders FolderStore
	// MCPAudit lists the audit rows of the MCP write tools
	// (GET /api/mcp/audit); nil answers 503.
	MCPAudit MCPAuditStore
	// Bindings owns the map node bindings; nil switches the binding
	// endpoints off and leaves every node's binding count at 0.
	Bindings *bindings.Service
	// Containers holds the binding suggestions of the Docker source; nil
	// leaves them out of GET /api/containers.
	Containers *docker.Tracker
	// Storage is the disk layout tracker; nil when not wired. Forgetting a
	// node drops its layout.
	Storage *disklayout.Tracker
	// Config is the live effective settings; with ConfigStore it serves
	// /api/config. nil switches the endpoints off.
	Config      *settings.Live
	ConfigStore ConfigStore
	// ImportNotice, when set, says why a config file is still read (the
	// one-time import could not run) and what to do; GET /api/config
	// carries it.
	ImportNotice string
	// Sealer opens the secrets key; nil or an error means no secret can be
	// stored (412).
	Sealer func() (*sealing.Sealer, error)
	// Getenv reads the environment; nil uses os.Getenv.
	Getenv func(string) string
	// Data lists the stores of the Data and retention page and compacts the
	// database; Housekeeping applies retention and takes snapshots on demand.
	// nil switches /api/data off.
	Data         DataStore
	Housekeeping Housekeeper
	// Stop stops the services cleanly and Exit ends the process, for
	// POST /api/config/restart; a nil Exit switches the endpoint off.
	Stop func()
	Exit func(code int)

	// AITasks keeps the target list of each AI task; nil switches
	// /api/ai/tasks off.
	AITasks AITaskStore
	// AIBuild builds a target for a connection test; nil switches the test
	// off.
	AIBuild func(ai.TargetConfig) (ai.Target, error)

	// Smart reads the stored SMART tests and reviews; nil switches
	// /api/smart off and leaves the verdict out of /api/disks.
	Smart SmartData
	// SmartReviewer queues manual reviews; nil answers 503.
	SmartReviewer SmartReviewer
	// SmartRun publishes smart-test-run with a payload to a node's agent and
	// returns the topic; nil when MQTT is off.
	SmartRun func(node string, payload []byte) (string, error)

	// Retire marks disks removed and lists the retirements; nil answers 503
	// on the retire route and an empty list of retired disks.
	Retire *diskretire.Service

	// Gate reads and writes the notification gate's decisions and verdicts;
	// nil answers 503 on /api/gate and leaves the gate out of the issue JSON.
	Gate channels.GateStore

	// Checks answers for the probe checks; nil answers 503 under /api/checks.
	Checks ChecksService

	aiPins      aiPins
	restartOnce sync.Once
	keyExports  exportLimiter
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/about", s.about)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("GET /api/hosts", s.hosts)
	mux.HandleFunc("GET /api/containers", s.containers)
	mux.HandleFunc("GET /api/disks", s.disks)
	mux.HandleFunc("GET /api/disks/retired", s.disksRetired)
	mux.HandleFunc("POST /api/disks/{component}/retire", s.diskRetire)
	mux.HandleFunc("GET /api/smart/hosts", s.smartHosts)
	mux.HandleFunc("GET /api/smart/tests", s.smartTests)
	mux.HandleFunc("GET /api/smart/reviews", s.smartReviews)
	mux.HandleFunc("POST /api/smart/reviews", s.smartReviewPost)
	mux.HandleFunc("POST /api/smart/hosts/{node}/run", s.smartRun)
	mux.HandleFunc("GET /api/agents/configs", s.agentConfigs)
	mux.HandleFunc("GET /api/agents/{node}/config", s.agentConfig)
	mux.HandleFunc("GET /api/storage", s.storageList)
	mux.HandleFunc("GET /api/storage/{node}", s.storageHost)
	mux.HandleFunc("GET /api/nodes", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.State.Nodes()) })
	mux.HandleFunc("GET /api/items", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, s.State.Items(r.URL.Query().Get("node")))
	})
	mux.HandleFunc("GET /api/holds", s.holdsList)
	mux.HandleFunc("PUT /api/holds/{node}", s.holdPut)
	mux.HandleFunc("DELETE /api/holds/{node}", s.holdDelete)
	mux.HandleFunc("POST /api/issue-numbers", s.issueNumberReserve)
	mux.HandleFunc("GET /api/gate/decisions", s.gateDecisionsList)
	mux.HandleFunc("GET /api/gate/decisions/{id}", s.gateDecisionGet)
	mux.HandleFunc("POST /api/gate/decisions/{id}/feedback", s.gateFeedbackPost)
	mux.HandleFunc("GET /api/issues", s.issues)
	mux.HandleFunc("GET /api/issues/{ref}", s.issue)
	mux.HandleFunc("POST /api/issues/{ref}/decisions", s.decide)
	mux.HandleFunc("POST /api/issues/{ref}/ack", s.ackIssue)
	mux.HandleFunc("GET /api/stacklight", s.getLight)
	mux.HandleFunc("POST /api/stacklight/preview", s.previewLight)
	mux.HandleFunc("GET /api/settings/stacklight", s.getLightSettings)
	mux.HandleFunc("PUT /api/settings/stacklight", s.putLightSettings)
	mux.HandleFunc("GET /api/dashboards", s.dashboardsList)
	mux.HandleFunc("POST /api/dashboards", s.dashboardCreate)
	mux.HandleFunc("GET /api/dashboards/{id}", s.dashboardGet)
	mux.HandleFunc("PATCH /api/dashboards/{id}", s.dashboardPatch)
	mux.HandleFunc("DELETE /api/dashboards/{id}", s.dashboardDelete)
	mux.HandleFunc("PUT /api/dashboards/{id}", s.dashboardPut)
	mux.HandleFunc("POST /api/dashboards/{id}/reset", s.dashboardReset)
	mux.HandleFunc("GET /api/dashboards/{id}/versions", s.dashboardVersions)
	mux.HandleFunc("GET /api/dashboards/{id}/versions/{n}", s.dashboardVersion)
	mux.HandleFunc("POST /api/dashboards/{id}/versions/{n}/rollback", s.dashboardRollback)
	mux.HandleFunc("GET /api/settings/dashboard", s.getDashboardSettings)
	mux.HandleFunc("PUT /api/settings/dashboard", s.putDashboardSettings)
	mux.HandleFunc("GET /api/mcp/audit", s.mcpAudit)
	mux.HandleFunc("GET /api/rules", s.rules)
	mux.HandleFunc("GET /api/rules/{id}", s.getRule)
	mux.HandleFunc("POST /api/rules", s.createRule)
	mux.HandleFunc("PATCH /api/rules/{id}", s.patchRule)
	mux.HandleFunc("DELETE /api/rules/{id}", s.deleteRule)
	mux.HandleFunc("PUT /api/rules/{id}/overrides/{node}", s.putOverride)
	mux.HandleFunc("DELETE /api/rules/{id}/overrides/{node}", s.deleteOverride)
	mux.HandleFunc("POST /api/rules/test", s.testRule)
	mux.HandleFunc("POST /api/rules/{id}/test", s.testRuleByID)
	mux.HandleFunc("POST /api/rules/{id}/check", s.checkRule)
	mux.HandleFunc("GET /api/history/sources", s.historySources)
	mux.HandleFunc("GET /api/history/series", s.historySeries)
	mux.HandleFunc("GET /api/nodes/{id}", s.getNodeDetail)
	mux.HandleFunc("DELETE /api/nodes/{id}", s.forgetNode)
	mux.HandleFunc("GET /api/nodes/{id}/agent", s.nodeAgent)
	mux.HandleFunc("POST /api/nodes/{id}/refresh", s.refreshNode)
	mux.HandleFunc("GET /api/map", s.getMap)
	mux.HandleFunc("POST /api/map/nodes", s.createMapNode)
	mux.HandleFunc("PATCH /api/map/nodes/{id}", s.patchMapNode)
	mux.HandleFunc("DELETE /api/map/nodes/{id}", s.deleteMapNode)
	mux.HandleFunc("POST /api/map/links", s.createMapLink)
	mux.HandleFunc("PATCH /api/map/links/{id}", s.patchMapLink)
	mux.HandleFunc("DELETE /api/map/links/{id}", s.deleteMapLink)
	mux.HandleFunc("POST /api/map/import", s.importMap)
	mux.HandleFunc("GET /api/channels", s.channelsList)
	mux.HandleFunc("GET /api/channels/events", s.channelEvents)
	mux.HandleFunc("POST /api/channels/{id}/test", s.channelTest)
	mux.HandleFunc("GET /api/channels/{id}/deliveries", s.channelDeliveries)
	mux.HandleFunc("GET /api/issues/{ref}/deliveries", s.issueDeliveries)
	mux.HandleFunc("GET /api/maintenance", s.maintList)
	mux.HandleFunc("POST /api/maintenance", s.maintCreate)
	mux.HandleFunc("POST /api/maintenance/switch", s.maintSwitch)
	mux.HandleFunc("GET /api/maintenance/{id}", s.maintGet)
	mux.HandleFunc("PATCH /api/maintenance/{id}", s.maintPatch)
	mux.HandleFunc("DELETE /api/maintenance/{id}", s.maintEnd)
	mux.HandleFunc("GET /api/prefs/{key}", s.prefGet)
	mux.HandleFunc("PUT /api/prefs/{key}", s.prefPut)
	s.accountRoutes(mux)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("POST /api/issues/{ref}/triage", s.askTriage)
	mux.HandleFunc("POST /api/issues/{ref}/notes", s.addAgentNote)
	mux.HandleFunc("GET /api/triage", s.triageState)
	mux.HandleFunc("GET /api/mcp/tokens", s.mcpTokensList)
	mux.HandleFunc("POST /api/mcp/tokens", s.mcpTokensCreate)
	mux.HandleFunc("DELETE /api/mcp/tokens/{id}", s.mcpTokensDelete)
	s.integrationRoutes(mux)
	s.brokerRoutes(mux)
	s.bindingRoutes(mux)
	s.configRoutes(mux)
	s.aiRoutes(mux)
	s.dataRoutes(mux)
	s.checkRoutes(mux)
	s.folderRoutes(mux)
	if s.MCP != nil {
		mux.Handle("/mcp", s.MCP)
	}
	if s.Ingest != nil {
		mux.Handle("POST /api/ingest", s.Ingest)
	}
	mux.Handle("/api/", http.NotFoundHandler())
	mux.Handle("/", webui.Handler())
	guarded := roleGuard(mux)
	if s.Auth == nil {
		return securityHeaders(s.crossOrigin(requireJSON(s.mcpWithToken(guarded, s.switchWithToken(guarded, mux)))))
	}
	s.Auth.Routes(mux)
	return securityHeaders(s.crossOrigin(requireJSON(s.mcpWithToken(guarded, s.switchWithToken(guarded, s.Auth.Middleware(guarded))))))
}

type health struct {
	Status   string `json:"status"`
	Version  string `json:"version"`
	Mode     string `json:"mode"`
	Database string `json:"database"`
	MQTT     string `json:"mqtt"`
	// MQTTBrokers is the state of each MQTT broker integration; omitted
	// when there is none.
	MQTTBrokers          []brokerHealth `json:"mqttBrokers,omitempty"`
	LastIngestAgeSeconds *float64       `json:"lastIngestAgeSeconds"`
	// Vault is "ok" or "unavailable"; left out without a vault channel. An
	// unavailable vault does not make the status degraded: deliveries wait.
	Vault string `json:"vault,omitempty"`
	// IngestAgeSeconds is the age of the last value per ingest path (mqtt,
	// webhook, probe), never per host. mqtt and webhook are listed as null
	// while configured and silent; probe appears once it has reported.
	IngestAgeSeconds map[string]*float64 `json:"ingestAgeSeconds"`
	// OutboxPending counts pending deliveries and notices; omitted when the
	// count is not available. OutboxOldestPendingSeconds is the age of the
	// oldest since it was queued, null when nothing is pending.
	OutboxPending              *int     `json:"outboxPending,omitempty"`
	OutboxOldestPendingSeconds *float64 `json:"outboxOldestPendingSeconds,omitempty"`
	LastSnapshotAt             string   `json:"lastSnapshotAt,omitempty"`
	LastSnapshotError          string   `json:"lastSnapshotError,omitempty"`
	// Triage lists each target with ok, unavailable or untested; omitted
	// without a triage service.
	Triage []triage.TargetState `json:"triage,omitempty"`
}

// ingestAges is the age in seconds of the last value per ingest path.
func (s *Server) ingestAges() map[string]*float64 {
	out := map[string]*float64{}
	if _, _, on := s.mqttHealth(); on {
		out["mqtt"] = nil
	}
	if s.Ingest != nil {
		out["webhook"] = nil
	}
	now := s.Now()
	for path, t := range s.State.LastIngestByPath() {
		age := now.Sub(t).Seconds()
		out[path] = &age
	}
	return out
}

// snapshot returns the last snapshot time (zero when none or unknown) and
// its error text.
func (s *Server) snapshot() (time.Time, string) {
	if s.LastSnapshot == nil {
		return time.Time{}, ""
	}
	t, err := s.LastSnapshot()
	if err != nil {
		return t, err.Error()
	}
	return t, ""
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	h := s.healthNow(r.Context())
	if h.Status != "ok" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(h)
		return
	}
	writeJSON(w, h)
}

// Health is the answer of GET /api/health; the MCP tool get_about adds it.
func (s *Server) Health(ctx context.Context) any { return s.healthNow(ctx) }

func (s *Server) healthNow(ctx context.Context) health {
	h := health{Status: "ok", Version: s.Version, Mode: "live", Database: "ok", MQTT: "off"}
	if s.Demo {
		h.Mode = "demo"
	}
	if s.Ping != nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := s.Ping(ctx); err != nil {
			h.Database, h.Status = err.Error(), "degraded"
		}
	}
	h.MQTT, h.MQTTBrokers, _ = s.mqttHealth()
	if s.Vault != nil {
		h.Vault = s.Vault()
	}
	if t := s.State.LastIngest(); !t.IsZero() {
		age := s.Now().Sub(t).Seconds()
		h.LastIngestAgeSeconds = &age
	}
	h.IngestAgeSeconds = s.ingestAges()
	if s.Backlog != nil {
		if n, oldest, err := s.Backlog(); err == nil {
			h.OutboxPending = &n
			if !oldest.IsZero() {
				age := s.Now().Sub(oldest).Seconds()
				h.OutboxOldestPendingSeconds = &age
			}
		}
	}
	snapAt, snapErr := s.snapshot()
	if !snapAt.IsZero() {
		h.LastSnapshotAt = snapAt.UTC().Format(time.RFC3339)
	}
	h.LastSnapshotError = snapErr
	if s.Triage != nil {
		h.Triage = s.Triage.TargetStates()
	}
	return h
}

func (s *Server) hosts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.hostsWithLights())
}

// events streams a "change" event at most once a second while the state
// changes, and a comment every 25 s so proxies keep the stream open.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, cancel := s.State.Subscribe()
	defer cancel()
	var pch, mch <-chan struct{}
	if s.Engine != nil {
		var pcancel func()
		pch, pcancel = s.Engine.Subscribe()
		defer pcancel()
	}
	if s.Map != nil {
		var mcancel func()
		mch, mcancel = s.Map.Subscribe()
		defer mcancel()
	}
	var wch <-chan struct{}
	if s.Maint != nil {
		var wcancel func()
		wch, wcancel = s.Maint.Subscribe()
		defer wcancel()
	}
	var ich <-chan struct{}
	if s.Integrations != nil {
		var icancel func()
		ich, icancel = s.Integrations.Subscribe()
		defer icancel()
	}
	fmt.Fprint(w, "retry: 5000\n\n")
	fl.Flush()
	keep := time.NewTicker(25 * time.Second)
	defer keep.Stop()
	var last time.Time
	push := func() bool {
		if wait := time.Second - time.Since(last); wait > 0 {
			select {
			case <-time.After(wait):
			case <-r.Context().Done():
				return false
			}
		}
		last = time.Now()
		fmt.Fprintf(w, "event: change\ndata: {\"at\":%q}\n\n", s.Now().UTC().Format(time.RFC3339))
		fl.Flush()
		return true
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keep.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			fl.Flush()
		case <-ch:
			if !push() {
				return
			}
		case <-pch:
			if !push() {
				return
			}
		case <-mch:
			if !push() {
				return
			}
		case <-wch:
			if !push() {
				return
			}
		case <-ich:
			if !push() {
				return
			}
		}
	}
}

func writeJSONBody(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
