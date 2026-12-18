package api

import (
	"net/http"
	"os"
	"strings"
)

// securityOverview is everything the Security settings page shows at once.
type securityOverview struct {
	Users struct {
		Total            int      `json:"total"`
		Admins           int      `json:"admins"`
		WithTwoFactor    int      `json:"withTwoFactor"`
		AdminsWithout2FA []string `json:"adminsWithout2fa"`
		TemporaryPass    int      `json:"temporaryPasswords"`
	} `json:"users"`
	SSO struct {
		Enabled        bool   `json:"enabled"`
		Name           string `json:"name"`
		SignupRole     string `json:"signupRole"`
		PasswordHidden bool   `json:"passwordHidden"`
		LinkedAccounts int    `json:"linkedAccounts"`
	} `json:"sso"`
	SessionDays    int             `json:"sessionDays"`
	TrustedProxies string          `json:"trustedProxies"`
	MetricsPublic  bool            `json:"metricsPublic"`
	HubActionsOff  bool            `json:"hubActionsOff"`
	SecretFromEnv  bool            `json:"secretFromEnv"`
	APIKeys        int             `json:"apiKeys"`
	PublicStatus   int             `json:"publicStatusPages"`
	Servers        []serverActions `json:"servers"`
}

type serverActions struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	IsLocal        bool   `json:"isLocal"`
	ActionsEnabled bool   `json:"actionsEnabled"`
	// LockedOff is set when the machine itself refuses actions
	// (MINDON_DISABLE_ACTIONS on the hub's own host).
	LockedOff bool `json:"lockedOff"`
}

// security returns the Security page's overview (admins only).
func (s *Server) security(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var out securityOverview
	users, err := s.Store.ListUsers(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load users")
		return
	}
	out.Users.AdminsWithout2FA = []string{}
	for _, u := range users {
		out.Users.Total++
		if u.TOTPEnabled {
			out.Users.WithTwoFactor++
		}
		if u.Role == "admin" {
			out.Users.Admins++
			if !u.TOTPEnabled && !u.SSO {
				out.Users.AdminsWithout2FA = append(out.Users.AdminsWithout2FA, u.Label())
			}
		}
		if u.MustChangePassword {
			out.Users.TemporaryPass++
		}
		if u.SSO {
			out.SSO.LinkedAccounts++
		}
	}
	o := s.Cfg.OIDC
	out.SSO.Enabled = o.Issuer != ""
	out.SSO.Name, out.SSO.SignupRole, out.SSO.PasswordHidden = o.Name, o.SignupRole, o.DisablePassword
	out.SessionDays = int(sessionTTL.Hours() / 24)
	out.TrustedProxies = strings.TrimSpace(s.Cfg.TrustedProxies)
	out.MetricsPublic = s.Cfg.MetricsPublic
	out.HubActionsOff = s.Cfg.DisableActions
	out.SecretFromEnv = os.Getenv("MINDON_SECRET") != ""
	if keys, err := s.Store.ListAPIKeys(ctx, 0); err == nil {
		out.APIKeys = len(keys)
	}
	if pages, err := s.Store.StatusPages(ctx); err == nil {
		for _, p := range pages {
			if p.Published {
				out.PublicStatus++
			}
		}
	}
	systems, err := s.Store.Systems(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load servers")
		return
	}
	out.Servers = []serverActions{}
	for _, x := range systems {
		if x.Status == "pending" {
			continue
		}
		out.Servers = append(out.Servers, serverActions{ID: x.ID, Name: x.Name, IsLocal: x.IsLocal, ActionsEnabled: x.ActionsEnabled, LockedOff: x.IsLocal && s.Cfg.DisableActions})
	}
	writeJSON(w, http.StatusOK, out)
}
