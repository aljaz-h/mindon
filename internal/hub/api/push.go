package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

type pushStatus struct {
	// PublicKey is what a browser subscribes with.
	PublicKey string             `json:"publicKey"`
	Devices   []store.PushDevice `json:"devices"` // the signed-in person's
	// Channel says whether an enabled push channel exists; without one,
	// devices only get the welcome message.
	Channel bool `json:"channel"`
}

type pushDeviceInput struct {
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

func (s *Server) hasPushChannel(ctx context.Context, enabledOnly bool) (bool, error) {
	list, err := s.Store.Channels(ctx)
	if err != nil {
		return false, err
	}
	for _, c := range list {
		if c.Type == "push" && (c.Enabled || !enabledOnly) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) getPush(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	key, err := s.Notifier.PushKey(r.Context())
	if err != nil {
		s.Log.Warn("push keys", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load push keys")
		return
	}
	devices, err := s.Store.PushDevices(r.Context(), u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load devices")
		return
	}
	ch, err := s.hasPushChannel(r.Context(), true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load channels")
		return
	}
	writeJSON(w, http.StatusOK, pushStatus{PublicKey: key, Devices: devices, Channel: ch})
}

// addPushDevice registers the browser that asks and sends it a first
// message, so a device is only kept when push really reaches it.
func (s *Server) addPushDevice(w http.ResponseWriter, r *http.Request) {
	var in pushDeviceInput
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	u, _ := currentUser(r)
	d := store.PushDevice{UserID: u.ID, Name: truncate(strings.TrimSpace(in.Name), 60), Endpoint: in.Endpoint, P256dh: in.Keys.P256dh, Auth: in.Keys.Auth}
	if d.Name == "" {
		d.Name = "Browser"
	}
	if err := notify.ValidatePushDevice(d); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	have, err := s.Store.PushDevices(r.Context(), u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load devices")
		return
	}
	known := false
	for _, h := range have {
		known = known || h.Endpoint == d.Endpoint
	}
	if !known && len(have) >= store.MaxPushDevices {
		writeError(w, http.StatusBadRequest, "too many devices: remove one first")
		return
	}
	if d, err = s.Store.SavePushDevice(r.Context(), d); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the device")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.Notifier.SendToDevice(ctx, d, notify.Message{Kind: "test", Title: "Mindon can reach this device",
		Body: "Alerts will show up here.", Link: s.hubURL(r), Time: time.Now()}); err != nil {
		if !known {
			_ = s.Store.DeletePushDevice(context.WithoutCancel(r.Context()), d.ID, 0)
		}
		s.Log.Warn("push to a new device failed", "err", err)
		writeError(w, http.StatusBadGateway, "the push service could not be reached from the hub: "+err.Error())
		return
	}
	// The first device of an admin also sets up the channel.
	if u.Role == "admin" {
		if exists, err := s.hasPushChannel(r.Context(), false); err == nil && !exists {
			if enc, err := s.Notifier.Seal(notify.Config{}); err == nil {
				if c, err := s.Store.SaveChannel(r.Context(), store.Channel{Name: "Phones & browsers", Type: "push", ConfigEnc: enc, Enabled: true, IsDefault: true}); err == nil {
					s.audit(r, "channel.save", c.Name, c.Type, true)
				}
			}
		}
	}
	s.audit(r, "push.device.add", d.Name, "", true)
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) deletePushDevice(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	id, _ := idParam(r, "id")
	if err := s.Store.DeletePushDevice(r.Context(), id, u.ID); err != nil {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	s.audit(r, "push.device.remove", "", "", true)
	w.WriteHeader(http.StatusNoContent)
}
