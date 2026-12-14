package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
)

const sensitiveValuePlaceholder = "********"

// maskSensitiveValue returns a masked version of a sensitive string, showing only
// a prefix hint (e.g., "xoxb-****...") so the user knows a value is set.
func maskSensitiveValue(value string) string {
	if value == "" {
		return ""
	}
	if len(value) <= 8 {
		return sensitiveValuePlaceholder
	}
	return value[:5] + sensitiveValuePlaceholder
}

// ConfigurationHandler handles the configuration management page.
func (h *AppHandler) ConfigurationHandler(w http.ResponseWriter, r *http.Request, slackService *services.SlackService) {
	if r.Method == "POST" {
		err := h.saveConfigurationSettings(r)
		if err != nil {
			log.Printf("Configuration save failed: %v", err)
			http.Error(w, "Unable to save configuration: "+err.Error(), http.StatusBadRequest)
			return
		}

		if h.ConfigCache != nil {
			h.ConfigCache.InvalidateAll()
		}
		if h.notifyConfigChange != nil {
			h.notifyConfigChange()
		}

		http.Redirect(w, r, "/admin/configuration", http.StatusSeeOther)
		return
	}

	configs, err := models.GetAllConfigurations(h.DB)
	if err != nil {
		http.Error(w, "Unable to load configuration", http.StatusInternalServerError)
		return
	}

	maskedConfigs := make(map[string]string)
	for k, v := range configs {
		if models.SensitiveKeys[k] {
			maskedConfigs[k] = maskSensitiveValue(v)
		} else {
			maskedConfigs[k] = v
		}
	}

	data, err := h.getCommonData(r, "Application Configuration")
	if err != nil {
		http.Error(w, "Unable to retrieve common data", http.StatusInternalServerError)
		return
	}
	data["Configs"] = maskedConfigs
	data["Timezones"] = timezoneOptions(services.DisplayTimezoneName(func(k string) (string, error) { return configs[k], nil }))
	data["DisplayTimezone"] = services.DisplayTimezoneName(func(k string) (string, error) { return configs[k], nil })
	data["ZendeskLoginRedirect"] = zendeskLoginRedirectURL()
	slaCfg := services.LoadSLAThresholdConfig(func(k string) (string, error) { return configs[k], nil })
	data["SLATiers"] = services.FormatTierList(slaCfg.TierMinutes)
	data["SLAMaxBreachAge"] = slaCfg.MaxBreachAgeHours
	data["SlackChannels"] = buildChannelList(slackService)

	h.renderTemplate(w, "templates/admin/configuration.html", data)
}

// saveConfigurationSettings saves the updated configuration settings to the database.
// Sensitive values that match the placeholder are skipped (user didn't change them).
func (h *AppHandler) saveConfigurationSettings(r *http.Request) error {
	if err := h.saveZendeskForm(r); err != nil {
		return err
	}
	if err := h.saveSLAThresholds(r); err != nil {
		return err
	}
	configs := map[string]string{
		"daily_summary_enabled":        r.FormValue("daily_summary_enabled"),
		"slack_app_token":              r.FormValue("slack_app_token"),
		"slack_bot_token":              r.FormValue("slack_bot_token"),
		"daily_alert_log_enabled":      r.FormValue("daily_alert_log_enabled"),
		"daily_alert_log_channel_id":   r.FormValue("daily_alert_log_channel_id"),
		"daily_alert_log_channel_name": r.FormValue("daily_alert_log_channel_name"),
		"daily_alert_log_time":         r.FormValue("daily_alert_log_time"),
		services.CfgDisplayTimezone:    validTimezone(r.FormValue(services.CfgDisplayTimezone)),
		CfgZendeskLoginAutoProvision:   lastFormValue(r, CfgZendeskLoginAutoProvision),
	}

	for key, value := range configs {
		if models.SensitiveKeys[key] && value == "" {
			continue
		}
		err := models.SetConfiguration(h.DB, key, value)
		if err != nil {
			log.Printf("Error saving config for key %s: %v", key, err)
			return err
		}
	}
	return nil
}

// lastFormValue returns the last submitted value for key. Checkboxes are paired
// with a hidden "false" input, so the checkbox value (if checked) comes last.
func lastFormValue(r *http.Request, key string) string {
	_ = r.ParseForm()
	vals := r.Form[key]
	if len(vals) == 0 {
		return ""
	}
	return vals[len(vals)-1]
}

// saveSLAThresholds validates and stores the SLA alert tiers.
func (h *AppHandler) saveSLAThresholds(r *http.Request) error {
	raw := strings.TrimSpace(r.FormValue("sla_tiers"))
	if raw == "" {
		return nil // field not on this form
	}
	tiers, err := services.ParseTierList(raw)
	if err != nil {
		return fmt.Errorf("SLA thresholds: %w", err)
	}
	maxAge, err := strconv.Atoi(strings.TrimSpace(r.FormValue("sla_max_breach_age")))
	if err != nil {
		maxAge = services.DefaultSLAThresholdConfig().MaxBreachAgeHours
	}
	cfg, err := services.SLAThresholdConfig{TierMinutes: tiers, MaxBreachAgeHours: maxAge}.Normalize()
	if err != nil {
		return fmt.Errorf("SLA thresholds: %w", err)
	}
	b, _ := json.Marshal(cfg)
	if err := models.SetConfiguration(h.DB, services.CfgSLAThresholds, string(b)); err != nil {
		return err
	}
	services.SetActiveSLAThresholds(cfg.Resolve())
	return nil
}

// timezoneOptions returns the picker's zones, adding current if it's a valid
// zone that isn't in the common list (for example one set before this list existed).
func timezoneOptions(current string) []services.TimezoneOption {
	opts := services.CommonTimezones
	for _, o := range opts {
		if o.Name == current {
			return opts
		}
	}
	if current == "" {
		return opts
	}
	return append([]services.TimezoneOption{{Name: current, Label: current}}, opts...)
}

// validTimezone returns tz if it names a real zone, otherwise "UTC".
func validTimezone(tz string) string {
	tz = strings.TrimSpace(tz)
	if _, err := time.LoadLocation(tz); err != nil || tz == "" {
		return "UTC"
	}
	return tz
}
