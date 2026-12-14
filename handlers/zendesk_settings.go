package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
)

// zendeskFormKeys are the Zendesk connection fields posted by the setup wizard and
// the configuration page (templates/partials/zendesk_auth.html).
var zendeskFormKeys = []string{
	services.CfgZendeskSubdomain,
	services.CfgZendeskAuthMode,
	services.CfgZendeskOAuthClientID,
	services.CfgZendeskOAuthClientSecret,
	services.CfgZendeskOAuthScope,
	services.CfgZendeskEmail,
	services.CfgZendeskAPIKey,
}

// zendeskSettingsFromForm resolves settings from posted form values. Blank secret
// fields fall back to the stored value so admins don't have to re-enter them.
func (h *AppHandler) zendeskSettingsFromForm(r *http.Request) *services.ZendeskSettings {
	return services.LoadZendeskSettings(func(key string) (string, error) {
		v := strings.TrimSpace(r.FormValue(key))
		if key == services.CfgZendeskSubdomain {
			v = services.NormalizeZendeskSubdomain(v)
		}
		if v == "" && models.SensitiveKeys[key] {
			return models.GetConfiguration(h.DB, key)
		}
		return v, nil
	})
}

// saveZendeskForm validates and persists the Zendesk connection fields.
func (h *AppHandler) saveZendeskForm(r *http.Request) error {
	settings := h.zendeskSettingsFromForm(r)
	if err := settings.Validate(); err != nil {
		return err
	}
	for _, key := range zendeskFormKeys {
		value := strings.TrimSpace(r.FormValue(key))
		switch key {
		case services.CfgZendeskSubdomain:
			value = settings.Subdomain
		case services.CfgZendeskAuthMode:
			value = settings.Mode
		}
		if models.SensitiveKeys[key] && value == "" {
			continue // keep the stored secret
		}
		if err := models.SetConfiguration(h.DB, key, value); err != nil {
			return fmt.Errorf("saving %s: %w", key, err)
		}
	}
	return nil
}

// TestZendeskHandler validates Zendesk credentials (OAuth or legacy token) and
// reports which Zendesk user TicketPulse will act as.
func (h *AppHandler) TestZendeskHandler(w http.ResponseWriter, r *http.Request) {
	settings := h.zendeskSettingsFromForm(r)
	if err := settings.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": capitalize(err.Error())})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	identity, err := services.VerifyZendeskConnection(ctx, settings, nil)
	if err != nil {
		log.Printf("TestZendesk: subdomain=%q mode=%s failed: %v", settings.Subdomain, settings.Mode, err)
		msg := "Connection failed: " + err.Error()
		var oe *services.OAuthError
		if errors.As(err, &oe) {
			switch oe.Code {
			case "invalid_client":
				msg = "Zendesk rejected the OAuth client identifier or secret."
			case "unauthorized_client":
				msg = "This OAuth client isn't allowed to use the client credentials grant. Make it a Confidential client in Admin Center."
			case "invalid_scope":
				msg = "The requested scope is outside the client's allowed scopes (" + settings.OAuthScope + ")."
			}
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}

	msg := fmt.Sprintf("Connected as %s (%s, %s).", identity.Name, identity.Email, identity.Role)
	if settings.Mode == services.ZendeskAuthModeOAuth {
		msg += " Notes and updates TicketPulse makes will be credited to this user."
	} else {
		msg += fmt.Sprintf(" Warning: API tokens stop working in %d days. Switch to OAuth.", daysUntil(services.ZendeskAPITokenSunset))
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"success": true, "message": msg})
}

// zendeskAuthNotice describes the legacy-token deprecation banner, or nil when the
// deployment already uses OAuth.
func (h *AppHandler) zendeskAuthNotice() map[string]interface{} {
	get := func(key string) (string, error) { return models.GetConfiguration(h.DB, key) }
	if h.ConfigCache != nil {
		get = h.ConfigCache.Get
	}
	s := services.LoadZendeskSettings(get)
	if !s.UsingLegacyToken() {
		return nil
	}
	return map[string]interface{}{
		"DaysLeft": daysUntil(services.ZendeskAPITokenSunset),
		"Date":     services.ZendeskAPITokenSunset.Format("January 2, 2006"),
	}
}

func daysUntil(t time.Time) int {
	d := int(math.Ceil(time.Until(t).Hours() / 24))
	if d < 0 {
		return 0
	}
	return d
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
