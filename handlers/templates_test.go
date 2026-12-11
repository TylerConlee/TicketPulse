package handlers

import (
	"bytes"
	"html/template"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
	"github.com/stretchr/testify/require"
)

// chdirRepoRoot makes template paths resolve when tests run from ./handlers.
func chdirRepoRoot(t *testing.T) {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Dir(filepath.Dir(file))
	wd, _ := os.Getwd()
	require.NoError(t, os.Chdir(root))
	t.Cleanup(func() { os.Chdir(wd) })
}

func renderPage(t *testing.T, page string, data map[string]interface{}) string {
	t.Helper()
	tpl, err := template.New("").Funcs(funcMap).ParseFiles("templates/layout.html", page)
	require.NoError(t, err)
	tpl, err = tpl.ParseGlob("templates/partials/*.html")
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, tpl.ExecuteTemplate(&buf, "layout.html", data), page)
	return buf.String()
}

func baseData(title string) map[string]interface{} {
	return map[string]interface{}{
		"Title":     title,
		"User":      models.User{ID: 1, Name: "Admin", Email: "a@example.com", Role: models.AdminRole},
		"CSRFField": template.HTML(""),
		"CSPNonce":  "nonce",
		"ZendeskAuthNotice": map[string]interface{}{
			"DaysLeft": 140, "Date": "April 30, 2027",
		},
	}
}

func TestTemplates_Diagnostics(t *testing.T) {
	chdirRepoRoot(t)
	d := baseData("Diagnostics")
	d["Zendesk"] = map[string]interface{}{"Subdomain": "acme", "Mode": "oauth", "ClientID": "tp", "Scope": "read write", "Legacy": false, "Configured": true, "SunsetDays": 140, "LoginActive": true}
	d["Health"] = services.HealthSnapshot{LastPollAt: time.Now(), LastPollOK: time.Now(), TokenExpiresAt: time.Now().Add(20 * time.Minute)}
	d["PollStatus"] = "ok"
	d["SlackReady"] = true
	d["SLAThresholds"] = services.DefaultSLAThresholdConfig().Resolve()
	d["ReasonCounts"] = []models.ReasonCount{{Reason: "sla_duplicate", Count: 3, Description: "x"}}
	d["Skipped"] = []models.SkippedAlertRow{{SkippedAlert: models.SkippedAlert{TicketID: 5, Tag: "vip", AlertType: "sla_reply", SkipReason: "sla_duplicate"}}}
	d["SkippedTotal"] = 1
	d["Reason"] = ""
	d["TicketFilter"] = int64(0)
	d["Page"] = 1
	d["HasNext"] = false
	d["Acks"] = []models.AckRow{{TicketID: 5, SlackUserName: "pat", SecondsToAck: 120}}
	d["AckLeaders"] = []models.AckLeader{{SlackUserName: "pat", Count: 1, AvgSeconds: 120}}
	d["AlertVolume"] = []models.AlertVolume{{AlertType: "sla_reply", Count: 2}}
	d["Subdomain"] = "acme"
	d["SkipReasons"] = models.SkipReasonDescriptions
	out := renderPage(t, "templates/admin/diagnostics.html", d)
	require.Contains(t, out, "Skipped alerts")
	require.Contains(t, out, "Switch to OAuth")
}

func TestTemplates_Configuration(t *testing.T) {
	chdirRepoRoot(t)
	d := baseData("Configuration")
	d["Configs"] = map[string]string{"zendesk_subdomain": "acme", "zendesk_api_key": "abcde********"}
	d["SlackChannels"] = buildChannelList(nil)
	d["ZendeskLoginRedirect"] = "https://tp.example.com/auth/zendesk/callback"
	d["SLATiers"] = "180, 120"
	d["SLAMaxBreachAge"] = 24
	out := renderPage(t, "templates/admin/configuration.html", d)
	require.Contains(t, out, `value="api_token" class="mt-0.5" checked`, "legacy mode preselected when only a token exists")
	require.Contains(t, out, "SLA alert thresholds")
}

func TestTemplates_Login(t *testing.T) {
	chdirRepoRoot(t)
	tpl, err := template.ParseFiles("templates/login.html")
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, tpl.Execute(&buf, map[string]interface{}{"GoogleEnabled": true, "ZendeskEnabled": true, "ZendeskHost": "acme.zendesk.com", "Error": ""}))
	require.Contains(t, buf.String(), "Sign in with Zendesk")
	require.Contains(t, buf.String(), "Sign in with Google")
}
