package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/backup"
)

// maxRestoreBytes bounds an uploaded backup.
const maxRestoreBytes = 4 << 30

type backupSettingsView struct {
	backup.Settings
	SecretSet bool `json:"secretSet"`
}

func redactBackup(set backup.Settings) backupSettingsView {
	v := backupSettingsView{Settings: set, SecretSet: set.S3.SecretKey != ""}
	v.S3.SecretKey = ""
	return v
}

func (s *Server) getBackups(w http.ResponseWriter, r *http.Request) {
	set, err := s.Backups.Settings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	runs, err := s.Store.Backups(r.Context(), 20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": redactBackup(set), "runs": runs, "restartAvailable": s.Restart != nil})
}

func (s *Server) putBackupSettings(w http.ResponseWriter, r *http.Request) {
	var in backup.Settings
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Folder = strings.TrimSpace(in.Folder)
	set, err := s.Backups.Save(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "backup.settings", set.Target, "", true)
	writeJSON(w, http.StatusOK, redactBackup(set))
}

func (s *Server) runBackup(w http.ResponseWriter, r *http.Request) {
	run, err := s.Backups.RunNow(r.Context())
	if err != nil && run.ID == 0 {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.audit(r, "backup.run", run.Name, run.Error, run.OK)
	writeJSON(w, http.StatusOK, run)
}

// downloadBackup streams a fresh gzip-compressed copy of the database.
func (s *Server) downloadBackup(w http.ResponseWriter, r *http.Request) {
	name := backup.FileName(time.Now())
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if _, err := s.Backups.Snapshot(r.Context(), w); err != nil {
		s.Log.Warn("backup download", "err", err)
		s.audit(r, "backup.download", name, err.Error(), false)
		return
	}
	s.audit(r, "backup.download", name, "", true)
}

// restoreBackup stages an uploaded backup; it replaces the database at the
// next start.
func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRestoreBytes)
	err := backup.StageRestore(r.Context(), s.Cfg.DataDir, r.Body)
	if err != nil {
		code := http.StatusBadRequest
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			code = http.StatusRequestEntityTooLarge
		}
		s.audit(r, "backup.restore", "", err.Error(), false)
		writeError(w, code, err.Error())
		return
	}
	s.audit(r, "backup.restore", "", "staged", true)
	writeJSON(w, http.StatusAccepted, map[string]any{"staged": true, "restartAvailable": s.Restart != nil})
}

// restartHub stops and starts the hub in place (finishing a restore).
func (s *Server) restartHub(w http.ResponseWriter, r *http.Request) {
	if s.Restart == nil {
		writeError(w, http.StatusNotImplemented, "restart the container or service yourself")
		return
	}
	s.audit(r, "hub.restart", "", "", true)
	w.WriteHeader(http.StatusAccepted)
	go func() {
		time.Sleep(300 * time.Millisecond) // let the response go out
		s.Restart()
	}()
}
