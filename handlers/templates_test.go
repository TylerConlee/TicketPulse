package handlers

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/TylerConlee/TicketPulse/integrations"
	"github.com/TylerConlee/TicketPulse/jobs"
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

func renderTestPage(t *testing.T, page string, data map[string]interface{}) string {
	t.Helper()
	tpl, err := loadTemplate("templates/layout.html", page)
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

	runner := jobs.NewRunner()
	runner.Register(&jobs.Job{Name: "zendesk-poll", Title: "Zendesk polling", Description: "Checks Zendesk.", Every: 5 * time.Minute,
		Run: func(context.Context) error { return errors.New("zendesk: 401 invalid_token") }})
	runner.Register(&jobs.Job{Name: "cs-sync", Title: "Customer Success sync", Description: "Syncs accounts.", Every: 5 * time.Minute,
		Enabled: func() bool { return false }, Run: func(context.Context) error { return nil }})
	_ = runner.RunOnce(context.Background(), "zendesk-poll")
	d["Jobs"] = runner.Statuses()
	d["JobQueued"] = "Zendesk polling"

	out := renderTestPage(t, "templates/admin/diagnostics.html", d)
	require.Contains(t, out, "Skipped alerts")
	require.Contains(t, out, "Switch to OAuth")
	require.Contains(t, out, "Background jobs")
	require.Contains(t, out, "zendesk: 401 invalid_token")
	require.Contains(t, out, `action="/admin/diagnostics/jobs/zendesk-poll/run"`)
	require.Contains(t, out, ">Off</span>")
	require.Contains(t, out, "Queued Zendesk polling to run now")
}

func TestTemplates_Configuration(t *testing.T) {
	chdirRepoRoot(t)
	d := baseData("Configuration")
	d["Configs"] = map[string]string{"zendesk_subdomain": "acme", "zendesk_api_key": "abcde********"}
	d["SlackChannels"] = buildChannelList(nil)
	d["ZendeskLoginRedirect"] = "https://tp.example.com/auth/zendesk/callback"
	d["SLATiers"] = "180, 120"
	d["SLAMaxBreachAge"] = 24
	d["Timezones"] = timezoneOptions("Europe/Berlin")
	d["DisplayTimezone"] = "Europe/Berlin"
	out := renderTestPage(t, "templates/admin/configuration.html", d)
	require.Contains(t, out, `<option value="Europe/Berlin" selected>`)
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

func sampleScored() []services.ScoredAccount {
	return []services.ScoredAccount{{
		CSAccountRow: models.CSAccountRow{CSOrg: models.CSOrg{OrgID: 1, Name: "Acme", Tier: "Enterprise", RenewalDate: "2027-01-10", ContractValue: 250000}, Watched: true},
		Activity:     &models.OrgActivity{OpenTickets: 3, UrgentOpen: 1, TotalTickets: 20},
		Health: services.HealthResult{Score: 62, Band: services.BandWatch, DaysToRenewal: 30, InRenewal: true, RenewalAtRisk: true, DaysSinceLast: 2,
			Signals: []services.HealthSignal{{Key: "urgent_open", Label: "High-priority tickets open", Detail: "1 open", Points: -8}, {Key: "good_csat", Label: "Positive CSAT", Detail: "1", Points: 2}}},
		Owner: &models.User{ID: 1, Name: "Olive"},
	}}
}

func TestTemplates_Accounts(t *testing.T) {
	chdirRepoRoot(t)
	d := baseData("Accounts")
	d["CSEnabled"] = true
	d["Settings"] = services.DefaultCustomerSuccessSettings()
	d["Sync"] = services.CSSyncResult{At: time.Now(), Backfilling: true}
	d["Accounts"] = toAccountViews(sampleScored())
	d["Counts"] = map[string]int{"all": 1, "watch": 1, "renewal": 1, "watched": 1}
	d["View"] = ""
	d["Query"] = ""
	d["Sort"] = ""
	d["Subdomain"] = "acme"
	d["TotalSynced"] = 1
	out := renderTestPage(t, "templates/accounts/index.html", d)
	require.Contains(t, out, "Acme")
	require.Contains(t, out, "$250,000")
	require.Contains(t, out, "High-priority tickets open")

	d["CSEnabled"] = false
	require.Contains(t, renderTestPage(t, "templates/accounts/index.html", d), "Customer Success is turned off")
}

func TestTemplates_AccountDetail(t *testing.T) {
	chdirRepoRoot(t)
	d := baseData("Acme")
	d["Account"] = toAccountViews(sampleScored())[0]
	d["Settings"] = services.DefaultCustomerSuccessSettings()
	d["Subdomain"] = "acme"
	d["HealthHistoryJSON"] = `[{"Date":"2026-12-10","Score":70}]`
	d["WeeklyJSON"] = `[]`
	d["HasHistory"] = true
	d["Users"] = []models.User{{ID: 1, Name: "Olive"}}
	d["SlackChannels"] = buildChannelList(nil)
	d["Tickets"] = []services.TicketSummary{{ID: 9, Subject: "Login broken", Status: "open", Priority: "urgent", UpdatedAt: time.Now()}}
	out := renderTestPage(t, "templates/accounts/detail.html", d)
	require.Contains(t, out, "Why this score")
	require.Contains(t, out, "Login broken")
	require.Contains(t, out, "Renewal at risk")
}

func TestTemplates_CSSettings(t *testing.T) {
	chdirRepoRoot(t)
	d := baseData("Customer Success Settings")
	s := services.DefaultCustomerSuccessSettings()
	s.RenewalDateField = "legacy_field"
	d["Settings"] = s
	d["EscalationTags"] = "escalated"
	d["SlackChannels"] = buildChannelList(nil)
	d["Saved"] = true
	d["Weekdays"] = []string{"Monday"}
	d["SyncedOrgs"] = 3
	d["OrgFields"] = []services.OrgField{{Key: "renewal", Title: "Renewal date", Type: "date", Active: true}}
	out := renderTestPage(t, "templates/admin/customer_success.html", d)
	require.Contains(t, out, "Organization field mapping")
	require.Contains(t, out, `value="legacy_field" selected`, "a mapped field missing from Zendesk stays visible")
}

func TestTemplates_BoardAndAlerts(t *testing.T) {
	chdirRepoRoot(t)
	d := baseData("Live SLA Board")
	d["Subdomain"] = "acme"
	require.Contains(t, renderTestPage(t, "templates/board.html", d), "boardColumns")

	tpl, err := template.New("").Funcs(funcMap).ParseFiles("templates/layout.html", "templates/alerts/index.html")
	require.NoError(t, err)
	a := baseData("Alerts")
	a["ChannelGroups"] = groupAlertsByChannel([]models.TagAlert{
		{ID: 1, Tag: "*", AlertType: "new_ticket", SlackChannelID: "C1", SlackChannelName: "cs",
			Conditions: (&services.RuleConditions{Priorities: []string{"urgent"}}).JSON()},
	})
	a["SlackChannels"] = buildChannelList(nil)
	a["AlertCount"] = 1
	var buf bytes.Buffer
	require.NoError(t, tpl.ExecuteTemplate(&buf, "layout.html", a))
	require.Contains(t, buf.String(), "Any tag")
	require.Contains(t, buf.String(), "Priority: urgent")
	require.Contains(t, buf.String(), "Preview on last 7 days")
}

func TestTemplates_Integrations(t *testing.T) {
	chdirRepoRoot(t)
	d := baseData("Integrations")
	failed := &integrations.CallStatus{Calls: 3, Failures: 1, LastSuccess: time.Now().Add(-time.Hour),
		LastError: "chat.postMessage: invalid_auth", LastErrorAt: time.Now()}
	d["Integrations"] = []*integrationView{
		{ID: "zendesk", Name: "Zendesk", Required: true, Configured: true,
			Capabilities: []string{"Read tickets"}, Writes: []string{"Assigns the ticket and adds an internal note."},
			Calls:       &integrations.CallStatus{Calls: 10, LastSuccess: time.Now()},
			LastTest:    &integrations.TestResult{At: time.Now(), OK: true, Detail: "Connected to acme"},
			SettingsURL: "/admin/configuration#zendesk-config", GuideURL: services.DocsBaseURL + "setup/zendesk/"},
		{ID: "slack", Name: "Slack", Required: true, Configured: true, Calls: failed,
			HasLive: true, Live: "Socket Mode connection_error", SettingsURL: "/admin/configuration#slack-config"},
		{ID: "hubspot", Name: "HubSpot", Configured: false, Calls: &integrations.CallStatus{}, SettingsURL: "/admin/hubspot"},
	}
	out := renderTestPage(t, "templates/admin/integrations.html", d)
	require.Contains(t, out, "Assigns the ticket and adds an internal note.")
	require.Contains(t, out, "Test passed")
	require.Contains(t, out, "chat.postMessage: invalid_auth")
	require.Contains(t, out, ">Problem</span>")
	require.Contains(t, out, ">Not connected</span>")
	require.Contains(t, out, "Nothing. Read only.")
	require.Contains(t, out, `action="/admin/integrations/zendesk/test"`)
}

func TestIntegrationViewStatus(t *testing.T) {
	v := &integrationView{Configured: true, Calls: &integrations.CallStatus{}}
	require.Equal(t, "waiting", v.Status())
	v.Calls = &integrations.CallStatus{Calls: 1, LastSuccess: time.Now()}
	require.Equal(t, "ok", v.Status())
	v.LastTest = &integrations.TestResult{At: time.Now().Add(time.Second), OK: false}
	require.Equal(t, "error", v.Status(), "a failed test newer than the last good call")
	v.Configured = false
	require.Equal(t, "not_configured", v.Status())
}

func TestTemplatesAreParsedOnce(t *testing.T) {
	chdirRepoRoot(t)
	t.Setenv("TEMPLATE_RELOAD", "")
	a, err := loadTemplate("templates/layout.html", "templates/profile.html")
	require.NoError(t, err)
	b, err := loadTemplate("templates/layout.html", "templates/profile.html")
	require.NoError(t, err)
	require.Same(t, a, b)

	t.Setenv("TEMPLATE_RELOAD", "true")
	c, err := loadTemplate("templates/layout.html", "templates/profile.html")
	require.NoError(t, err)
	require.NotSame(t, a, c)
}

func TestEveryPageTemplateParses(t *testing.T) {
	chdirRepoRoot(t)
	for _, files := range [][]string{
		{"templates/layout.html", "templates/dashboard.html"},
		{"templates/layout.html", "templates/profile.html"},
		{"templates/layout.html", "templates/alerts/index.html"},
		{"templates/layout.html", "templates/alerts/history.html"},
		{"templates/setup/wizard.html"},
		{"templates/login.html"},
	} {
		_, err := loadTemplate(files...)
		require.NoError(t, err, files)
	}
}
