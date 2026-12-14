package handlers

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"

	"github.com/TylerConlee/TicketPulse/buildinfo"
	"github.com/TylerConlee/TicketPulse/jobs"
	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
)

const diagnosticsPageSize = 50

// DiagnosticsHandler renders connection health, skipped alerts and acknowledgments.
func (h *AppHandler) DiagnosticsHandler(w http.ResponseWriter, r *http.Request, slackService *services.SlackService, runner *jobs.Runner) {
	data, err := h.getCommonData(r, "Diagnostics")
	if err != nil {
		http.Error(w, "Unable to retrieve common data", http.StatusInternalServerError)
		return
	}

	get := func(key string) (string, error) { return models.GetConfiguration(h.DB, key) }
	if h.ConfigCache != nil {
		get = h.ConfigCache.Get
	}
	zd := services.LoadZendeskSettings(get)
	health := services.Health.Snapshot()

	reason := r.URL.Query().Get("reason")
	ticketID, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Query().Get("ticket"), "#"), 10, 64)
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}

	reasonCounts, _ := models.GetSkippedAlertReasonCounts(h.DB, 7)
	skipped, skippedTotal, _ := models.GetRecentSkippedAlerts(h.DB, reason, ticketID, diagnosticsPageSize, (page-1)*diagnosticsPageSize)
	acks, _ := models.GetRecentAcknowledgments(h.DB, 25)
	leaders, _ := models.GetAcknowledgmentLeaders(h.DB, 30)
	volume, _ := models.GetAlertVolumeByType(h.DB, 7)

	viewer := h.getCurrentUser(r)
	loc := h.displayLocation(&viewer)
	for i := range skipped {
		skipped[i].CreatedAt = models.FormatInZone(skipped[i].CreatedAt, loc)
	}
	for i := range acks {
		acks[i].AcknowledgedAt = models.FormatInZone(acks[i].AcknowledgedAt, loc)
	}

	data["Zendesk"] = map[string]interface{}{
		"Subdomain":   zd.Subdomain,
		"Mode":        zd.Mode,
		"ClientID":    zd.OAuthClientID,
		"Scope":       zd.OAuthScope,
		"Legacy":      zd.UsingLegacyToken(),
		"Configured":  zd.Validate() == nil,
		"SunsetDays":  daysUntil(services.ZendeskAPITokenSunset),
		"LoginActive": zd.Subdomain != "" && zd.HasOAuth(),
	}
	data["Health"] = health
	if runner != nil {
		statuses := runner.Statuses()
		data["Jobs"] = statuses
		if ran := r.URL.Query().Get("ran"); ran != "" {
			for _, st := range statuses {
				if st.Name == ran {
					data["JobQueued"] = st.Title
				}
			}
		}
	}
	if t, err := time.Parse(time.RFC3339, buildinfo.Date); err == nil {
		data["BuildDate"] = t.UTC().Format("Jan 2, 2006")
	}
	data["PollStatus"] = pollStatus(health)
	data["SlackReady"] = slackService != nil && slackService.IsReady()
	data["SLAThresholds"] = services.ActiveSLAThresholds()
	data["ReasonCounts"] = reasonCounts
	data["Skipped"] = skipped
	data["SkippedTotal"] = skippedTotal
	data["Reason"] = reason
	data["TicketFilter"] = ticketID
	data["Page"] = page
	data["HasNext"] = page*diagnosticsPageSize < skippedTotal
	data["Acks"] = acks
	data["AckLeaders"] = leaders
	data["AlertVolume"] = volume
	data["Subdomain"] = zd.Subdomain
	data["SkipReasons"] = models.SkipReasonDescriptions

	h.renderTemplate(w, "templates/admin/diagnostics.html", data)
}

func pollStatus(h *services.HealthSnapshot) string {
	switch {
	case h.LastPollAt.IsZero():
		return "waiting"
	case h.LastPollError != "":
		return "error"
	case time.Since(h.LastPollOK) > 15*time.Minute:
		return "stale"
	default:
		return "ok"
	}
}

// humanAgo renders a time as "3m ago".
func humanAgo(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := time.Since(t)
	if d < 0 {
		return "in " + humanDuration(-d)
	}
	if d < time.Second {
		return "just now"
	}
	if d >= 24*time.Hour {
		days := int(d.Hours() / 24)
		if days == 1 {
			return "1 day ago"
		}
		return fmt.Sprintf("%d days ago", days)
	}
	return humanDuration(d) + " ago"
}

// humanDuration renders a duration compactly ("2h 5m", "45s").
func humanDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		if int(d.Minutes())%60 == 0 {
			return fmt.Sprintf("%dh", int(d.Hours()))
		}
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func humanSeconds(s float64) string {
	if s < 0 || math.IsNaN(s) {
		return "n/a"
	}
	return humanDuration(time.Duration(s) * time.Second)
}

func zendeskTicketURL(subdomain string, id int64) string {
	return fmt.Sprintf("https://%s.zendesk.com/agent/tickets/%d", subdomain, id)
}

func zendeskOrgURL(subdomain string, id int64) string {
	return fmt.Sprintf("https://%s.zendesk.com/agent/organizations/%d", subdomain, id)
}

func init() {
	funcMap["ago"] = humanAgo
	funcMap["dur"] = humanDuration
	funcMap["secs"] = humanSeconds
	funcMap["ticketURL"] = zendeskTicketURL
	funcMap["orgURL"] = zendeskOrgURL
	funcMap["add"] = func(a, b int) int { return a + b }
	funcMap["sub"] = func(a, b int) int { return a - b }
	funcMap["humanize"] = func(s string) string { return strings.ReplaceAll(s, "_", " ") }
	funcMap["money"] = func(v float64) string {
		if v == 0 {
			return "-"
		}
		whole := int64(math.Round(v))
		str := strconv.FormatInt(whole, 10)
		var out []byte
		for i, c := range []byte(str) {
			if i > 0 && (len(str)-i)%3 == 0 {
				out = append(out, ',')
			}
			out = append(out, c)
		}
		return "$" + string(out)
	}
	funcMap["pct"] = func(v float64) string { return fmt.Sprintf("%.0f%%", v*100) }
	funcMap["deref"] = func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
}

func init() {
	// dict builds a map for passing several values to a sub-template.
	funcMap["dict"] = func(kv ...interface{}) map[string]interface{} {
		m := make(map[string]interface{}, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			if k, ok := kv[i].(string); ok {
				m[k] = kv[i+1]
			}
		}
		return m
	}
	// worstSignal returns the largest negative health signal, or nil.
	funcMap["worstSignal"] = func(h services.HealthResult) *services.HealthSignal {
		var worst *services.HealthSignal
		for i := range h.Signals {
			if h.Signals[i].Points < 0 && (worst == nil || h.Signals[i].Points < worst.Points) {
				worst = &h.Signals[i]
			}
		}
		return worst
	}
	funcMap["neg"] = func(n int) int { return -n }
}

func init() {
	funcMap["ruleSummary"] = func(raw string) string { return services.ParseRuleConditions(raw).Summary() }
}

// RunJobHandler queues a background job to run now (Diagnostics' "Run now").
func (h *AppHandler) RunJobHandler(w http.ResponseWriter, r *http.Request, runner *jobs.Runner) {
	name := mux.Vars(r)["name"]
	if runner == nil || !runner.Trigger(name) {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/admin/diagnostics?ran="+url.QueryEscape(name)+"#jobs", http.StatusSeeOther)
}
