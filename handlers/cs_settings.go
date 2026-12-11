package handlers

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
)

// CSSettingsHandler shows and saves Customer Success settings (admins only).
func (h *AppHandler) CSSettingsHandler(w http.ResponseWriter, r *http.Request, slackService *services.SlackService, cs *services.CSService) {
	if r.Method == http.MethodPost {
		cfg := csSettingsFromForm(r, services.LoadCustomerSuccessSettings(h.configGetter()))
		if err := models.SetConfiguration(h.DB, services.CfgCSSettings, cfg.JSON()); err != nil {
			http.Error(w, "Unable to save settings", http.StatusInternalServerError)
			return
		}
		if h.ConfigCache != nil {
			h.ConfigCache.Invalidate(services.CfgCSSettings)
		}
		if r.FormValue("action") == "resync" && cs != nil {
			_ = cs.ResetTicketSync()
		}
		if (r.FormValue("action") == "sync" || r.FormValue("action") == "resync") && cs != nil && cfg.Enabled {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
				defer cancel()
				if res := cs.SyncOnce(ctx); res.Err != "" {
					log.Println("Manual Customer Success sync failed:", res.Err)
				}
			}()
		}
		http.Redirect(w, r, "/admin/customer-success?saved=1", http.StatusSeeOther)
		return
	}

	data, err := h.getCommonData(r, "Customer Success Settings")
	if err != nil {
		http.Error(w, "Unable to retrieve common data", http.StatusInternalServerError)
		return
	}
	cfg := services.LoadCustomerSuccessSettings(h.configGetter())
	data["Settings"] = cfg
	data["EscalationTags"] = strings.Join(cfg.EscalationTags, ", ")
	data["SlackChannels"] = buildChannelList(slackService)
	data["Saved"] = r.URL.Query().Get("saved") == "1"
	data["Weekdays"] = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
	if cs != nil {
		data["Sync"] = cs.LastResult()
	}
	data["SyncedOrgs"] = models.CountCSOrgs(r.Context(), h.DB)

	// Organization fields come live from Zendesk for the mapping dropdowns.
	zd := services.LoadZendeskSettings(h.configGetter())
	if zc, err := services.NewZendeskClientFromSettings(zd, h.DB, &http.Client{}); err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		fields, ferr := zc.ListOrganizationFields(ctx)
		cancel()
		if ferr != nil {
			data["FieldsError"] = "Couldn't load organization fields from Zendesk: " + ferr.Error()
		}
		var active []services.OrgField
		for _, f := range fields {
			if f.Active {
				active = append(active, f)
			}
		}
		data["OrgFields"] = active
	} else {
		data["FieldsError"] = "Connect Zendesk first to map organization fields."
	}
	h.renderTemplate(w, "templates/admin/customer_success.html", data)
}

func csSettingsFromForm(r *http.Request, cur services.CustomerSuccessSettings) services.CustomerSuccessSettings {
	_ = r.ParseForm()
	num := func(key string, def int) int {
		if v, err := strconv.Atoi(strings.TrimSpace(r.FormValue(key))); err == nil && v >= 0 {
			return v
		}
		return def
	}
	cfg := cur
	cfg.Enabled = lastFormValue(r, "enabled") == "true"
	cfg.RenewalDateField = r.FormValue("renewal_date_field")
	cfg.ContractValueField = r.FormValue("contract_value_field")
	cfg.TierField = r.FormValue("tier_field")
	cfg.OwnerField = r.FormValue("owner_field")
	cfg.RenewalWindowDays = num("renewal_window_days", cur.RenewalWindowDays)
	cfg.SilenceDays = num("silence_days", cur.SilenceDays)
	cfg.HistoryDays = num("history_days", cur.HistoryDays)
	cfg.HealthDropThreshold = num("health_drop_threshold", cur.HealthDropThreshold)
	cfg.AlertChannelID = r.FormValue("alert_channel_id")
	cfg.AlertChannelName = r.FormValue("alert_channel_name")
	cfg.AlertOnRenewal = lastFormValue(r, "alert_on_renewal") == "true"
	cfg.DigestEnabled = lastFormValue(r, "digest_enabled") == "true"
	cfg.DigestWeekday = r.FormValue("digest_weekday")
	cfg.DigestTime = r.FormValue("digest_time")
	if tz := strings.TrimSpace(r.FormValue("digest_timezone")); tz != "" {
		if _, err := time.LoadLocation(tz); err == nil {
			cfg.DigestTZ = tz
		}
	}
	cfg.EscalationTags = nil
	for _, t := range strings.FieldsFunc(r.FormValue("escalation_tags"), func(c rune) bool { return c == ',' || c == ' ' }) {
		cfg.EscalationTags = append(cfg.EscalationTags, t)
	}
	w := cur.Weights
	cfg.Weights = services.HealthWeights{
		UrgentOpen: num("w_urgent_open", w.UrgentOpen), UrgentOpenCap: num("w_urgent_open_cap", w.UrgentOpenCap),
		SLABreach: num("w_sla_breach", w.SLABreach), SLABreachCap: num("w_sla_breach_cap", w.SLABreachCap),
		BadCSAT: num("w_bad_csat", w.BadCSAT), BadCSATCap: num("w_bad_csat_cap", w.BadCSATCap),
		GoodCSAT: num("w_good_csat", w.GoodCSAT), GoodCSATCap: num("w_good_csat_cap", w.GoodCSATCap),
		Escalation: num("w_escalation", w.Escalation), EscalationCap: num("w_escalation_cap", w.EscalationCap),
		VolumeSpike: num("w_volume_spike", w.VolumeSpike), Silence: num("w_silence", w.Silence),
		BacklogPerTicket: num("w_backlog", w.BacklogPerTicket), BacklogCap: num("w_backlog_cap", w.BacklogCap),
	}
	return cfg
}
