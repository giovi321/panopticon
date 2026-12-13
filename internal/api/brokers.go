package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/brokers"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// defaultBrokerKey is the setting that names the default MQTT broker.
const defaultBrokerKey = "mqtt.default_broker"

// brokerRoutes adds /api/brokers. Without a broker manager the routes answer
// 404.
func (s *Server) brokerRoutes(mux *http.ServeMux) {
	if s.Brokers == nil {
		return
	}
	mux.HandleFunc("GET /api/brokers", s.brokersGet)
	mux.HandleFunc("PUT /api/brokers/default", s.brokersPutDefault)
}

func (s *Server) brokersGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.Brokers.Overview())
}

type defaultBrokerBody struct {
	ID string `json:"id"`
}

// brokersPutDefault makes an mqtt instance the default broker; an empty id
// clears the setting, so the earliest-created instance is the default.
func (s *Server) brokersPutDefault(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) || !s.configReady(w) {
		return
	}
	var b defaultBrokerBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		badRequest(w, "body must be {\"id\": \"<mqtt instance id>\"}")
		return
	}
	if b.ID != "" && !s.Brokers.IsInstance(b.ID) {
		badRequest(w, strconv.Quote(b.ID)+" is not an MQTT broker integration")
		return
	}
	raw, _ := json.Marshal(b.ID)
	draft := map[string]json.RawMessage{defaultBrokerKey: raw}
	s.Config.Lock()
	cur := s.Config.Get()
	next, err := settings.Candidate(*cur, "general", draft)
	var blocked settings.ErrNotEditable
	switch {
	case errors.As(err, &blocked):
		s.Config.Unlock()
		configError(w, http.StatusConflict, err.Error(), blocked.Keys)
		return
	case err != nil:
		s.Config.Unlock()
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	who := actor.From(r.Context())
	if err := s.ConfigStore.PutSettings([]store.SettingRow{{Key: defaultBrokerKey, Value: raw}}, who, configVia); err != nil {
		s.Config.Unlock()
		configError(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	next = next.WithActor(who, defaultBrokerKey)
	s.Config.Swap(&next, []string{"general"})
	s.Config.Unlock()
	s.Brokers.Changed()
	writeJSON(w, s.Brokers.Overview())
}

// brokerHealth is one broker in /api/health.
type brokerHealth struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
	// Status is connected, disconnected or disabled.
	Status string `json:"status"`
}

// mqttHealth is the mqtt field of /api/health (connected when every enabled
// broker is connected, disconnected otherwise, off without an enabled
// broker), each broker's state, and whether MQTT is on at all.
func (s *Server) mqttHealth() (status string, list []brokerHealth, on bool) {
	if s.Brokers == nil {
		if s.MQTT == nil {
			return "off", nil, false
		}
		if s.MQTT() {
			return "connected", nil, true
		}
		return "disconnected", nil, true
	}
	ov := s.Brokers.Overview()
	status = "off"
	for _, b := range ov.Brokers {
		bh := brokerHealth{ID: b.ID, Name: b.Name, Default: b.Default, Status: "disabled"}
		if b.Enabled {
			on = true
			bh.Status = "disconnected"
			if b.Connected {
				bh.Status = "connected"
			}
			switch {
			case status == "off" && b.Connected:
				status = "connected"
			case !b.Connected:
				status = "disconnected"
			}
		}
		list = append(list, bh)
	}
	return status, list, on
}

// brokerStates lists every broker and whether it is connected, for the
// metrics.
func (s *Server) brokerStates() []brokers.Status {
	if s.Brokers == nil {
		return nil
	}
	return s.Brokers.Overview().Brokers
}
