package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/logs"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

type containerDetail struct {
	ingest.LiveContainer
	SystemID       string       `json:"systemId"`
	SystemName     string       `json:"systemName"`
	LogStorage     string       `json:"logStorage"`
	StoresLogs     bool         `json:"storesLogs"`
	ActionsEnabled bool         `json:"actionsEnabled"`
	AgentActions   bool         `json:"agentActions"`
	AgentOnline    bool         `json:"agentOnline"`
	LastAlert      *store.Event `json:"lastAlert"`
}

func containerIDParam(r *http.Request) (int64, error) {
	return strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
}

// target resolves the container in the URL, writing the error response
// itself when it fails.
func (s *Server) target(w http.ResponseWriter, r *http.Request) (logs.Target, bool) {
	id, err := containerIDParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad container id")
		return logs.Target{}, false
	}
	t, err := s.Logs.Resolve(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "container not found")
		return t, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load container")
		return t, false
	}
	return t, true
}

func (s *Server) getContainer(w http.ResponseWriter, r *http.Request) {
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	c, sys := t.Container, t.System
	d := containerDetail{SystemID: sys.ID, SystemName: sys.Name, LogStorage: c.LogStorage, ActionsEnabled: sys.ActionsEnabled,
		AgentActions: sys.HasFeature(protocol.FeatureActions), AgentOnline: s.Relay.Online(sys.ID)}
	d.StoresLogs = c.LogStorage == "on" || (c.LogStorage == "inherit" && sys.LogStorage)
	d.LiveContainer = ingest.LiveContainer{ID: c.ID}
	d.DockerID, d.Name, d.Image, d.State, d.Status, d.Health = c.DockerID, c.Name, c.Image, c.State, c.Status, c.Health
	d.RestartCount, d.Created, d.StartedAt, d.Labels, d.Ports = c.RestartCount, c.Created, c.StartedAt, c.Labels, c.Ports
	for _, lc := range s.Ingest.Snapshot(sys.ID).Containers {
		if lc.Name == c.Name {
			d.LiveContainer = lc
		}
	}
	if evs, err := s.Store.Events(r.Context(), store.EventFilter{ContainerID: c.ID, Kind: "logs.alert"}, 1); err == nil && len(evs) > 0 {
		d.LastAlert = &evs[0]
	}
	writeJSON(w, http.StatusOK, d)
}

// patchContainer changes a container's log storage override.
func (s *Server) patchContainer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		LogStorage string `json:"logStorage"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.LogStorage != "inherit" && in.LogStorage != "on" && in.LogStorage != "off" {
		writeError(w, http.StatusBadRequest, "logStorage must be inherit, on or off")
		return
	}
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	if err := s.Store.SetContainerLogStorage(r.Context(), t.Container.ID, in.LogStorage); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save")
		return
	}
	s.audit(r, "container.log_storage", t.System.Name+"/"+t.Container.Name, in.LogStorage, true)
	s.Logs.Reconcile()
	s.getContainer(w, r)
}

var actionTimeouts = map[string]time.Duration{
	protocol.ActionStart:        time.Minute,
	protocol.ActionStop:         time.Minute,
	protocol.ActionRestart:      2 * time.Minute,
	protocol.ActionRemove:       time.Minute,
	protocol.ActionPullRecreate: 15 * time.Minute,
}

// checkActions explains why actions are not possible on a system, or "".
func (s *Server) checkActions(sys store.System, feature string) (int, string) {
	switch {
	case !sys.ActionsEnabled:
		return http.StatusForbidden, fmt.Sprintf("Container actions are turned off for %s. An admin can turn them on in the server's settings.", sys.Name)
	case !s.Relay.Online(sys.ID):
		return http.StatusConflict, sys.Name + " is offline"
	case !sys.HasFeature(feature):
		return http.StatusConflict, "The agent on " + sys.Name + " does not allow this (it runs with DISABLE_ACTIONS, or it needs an update)"
	}
	return 0, ""
}

func (s *Server) containerAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	timeout, known := actionTimeouts[in.Action]
	if !known {
		writeError(w, http.StatusBadRequest, "unknown action")
		return
	}
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	target := t.System.Name + "/" + t.Container.Name
	if code, msg := s.checkActions(t.System, protocol.FeatureActions); code != 0 {
		s.audit(r, "container."+in.Action, target, msg, false)
		writeError(w, code, msg)
		return
	}
	res, err := s.Relay.Run(r.Context(), t.System.ID, protocol.ActionRun{Action: in.Action, DockerID: t.Container.DockerID}, timeout)
	if err != nil {
		s.audit(r, "container."+in.Action, target, err.Error(), false)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if !res.OK {
		s.audit(r, "container."+in.Action, target, res.Error, false)
		writeError(w, http.StatusUnprocessableEntity, res.Error)
		return
	}
	s.audit(r, "container."+in.Action, target, res.Message, true)
	writeJSON(w, http.StatusOK, res)
}

// containerInstances lists the Docker containers that had this container's
// name: the current one and the ones replaced before it.
func (s *Server) containerInstances(w http.ResponseWriter, r *http.Request) {
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	list, err := s.Store.ContainerInstances(r.Context(), t.Container.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load container history")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// containerInspect returns `docker inspect` for a container, with secret
// looking environment values masked by the agent. Admins only; it changes
// nothing, so it works with container actions off.
func (s *Server) containerInspect(w http.ResponseWriter, r *http.Request) {
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	target := t.System.Name + "/" + t.Container.Name
	res, err := s.Relay.Run(r.Context(), t.System.ID, protocol.ActionRun{Action: protocol.ActionInspect, DockerID: t.Container.DockerID}, 15*time.Second)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if !res.OK {
		msg := res.Error
		if strings.Contains(msg, "unknown action") {
			msg = "the agent on " + t.System.Name + " is too old to inspect containers: update it"
		}
		writeError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	s.audit(r, "container.inspect", target, "", true)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(res.Message))
}

// containerShell bridges a browser terminal (xterm.js) to a shell in the
// container. Binary frames carry keystrokes and output; text frames carry
// {"type":"resize","cols":…,"rows":…} from the browser and
// {"type":"exit","code":…,"reason":…} to it.
func (s *Server) containerShell(w http.ResponseWriter, r *http.Request) {
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	target := t.System.Name + "/" + t.Container.Name
	if code, msg := s.checkActions(t.System, protocol.FeatureExec); code != 0 {
		s.audit(r, "container.shell", target, msg, false)
		writeError(w, code, msg)
		return
	}
	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
	conn, err := websocket.Accept(w, r, nil) // checks Origin against Host
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 10)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := make(chan []byte, 1024)
	type exitInfo struct {
		Type   string `json:"type"`
		Code   int    `json:"code"`
		Reason string `json:"reason,omitempty"`
	}
	exited := make(chan exitInfo, 1)
	exec, err := s.Relay.StartExec(ctx, t.System.ID, t.Container.DockerID, cols, rows,
		func(b []byte) {
			select {
			case out <- b:
			default: // the browser cannot keep up; dropping is better than stalling the agent
			}
		},
		func(code int, reason string) { exited <- exitInfo{Type: "exit", Code: code, Reason: reason} })
	if err != nil {
		s.audit(r, "container.shell", target, err.Error(), false)
		_ = conn.Close(websocket.StatusInternalError, truncate(err.Error(), 100))
		return
	}
	defer exec.Close()
	s.audit(r, "container.shell", target, "opened a shell", true)

	go func() {
		defer cancel()
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				_ = exec.Input(ctx, data)
				continue
			}
			var msg struct {
				Type string `json:"type"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if json.Unmarshal(data, &msg) == nil && msg.Type == "resize" {
				_ = exec.Resize(ctx, msg.Cols, msg.Rows)
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case b := <-out:
			if err := conn.Write(ctx, websocket.MessageBinary, b); err != nil {
				return
			}
		case x := <-exited:
			// Flush output that arrived before the exit.
			for len(out) > 0 {
				_ = conn.Write(ctx, websocket.MessageBinary, <-out)
			}
			b, _ := json.Marshal(x)
			_ = conn.Write(ctx, websocket.MessageText, b)
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// updateSystemSettings changes per-server switches (admins only).
func (s *Server) updateSystemSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ActionsEnabled *bool `json:"actionsEnabled"`
		LogStorage     *bool `json:"logStorage"`
		Paused         *bool `json:"paused"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := chi.URLParam(r, "id")
	sys, err := s.Store.System(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "system not found")
		return
	}
	if err := s.Store.UpdateSystemSettings(r.Context(), id, store.SystemSettings{ActionsEnabled: in.ActionsEnabled, LogStorage: in.LogStorage, Paused: in.Paused}); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save settings")
		return
	}
	if in.ActionsEnabled != nil {
		s.audit(r, "system.actions", sys.Name, onOff(*in.ActionsEnabled), true)
	}
	if in.LogStorage != nil {
		s.audit(r, "system.log_storage", sys.Name, onOff(*in.LogStorage), true)
	}
	if in.Paused != nil {
		s.Ingest.SetPaused(id, *in.Paused)
		s.audit(r, "system.pause", sys.Name, onOff(*in.Paused), true)
	}
	s.Logs.Reconcile()
	sys, _ = s.Store.System(r.Context(), id)
	s.Live.Publish("", "system.update", sys)
	writeJSON(w, http.StatusOK, sys)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
