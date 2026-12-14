package services

import (
	"encoding/json"
	"strings"
)

// CfgCSSettings stores CustomerSuccessSettings as JSON in the configuration table.
const CfgCSSettings = "cs_settings"

// csSettingsVersion is the current CustomerSuccessSettings schema version.
const csSettingsVersion = 1

// CustomerSuccessSettings configures account health and alerts. Everything is
// expressed in terms any Zendesk account has: organizations, their custom fields,
// tickets, tags, CSAT and SLA policies. Company-specific meaning comes from which
// organization fields the admin maps.
type CustomerSuccessSettings struct {
	// Version is the schema version the document was written with.
	Version int `json:"version,omitempty"`

	Enabled bool `json:"enabled"`

	// Zendesk organization field keys (from /api/v2/organization_fields).
	RenewalDateField   string `json:"renewal_date_field"`
	ContractValueField string `json:"contract_value_field"`
	TierField          string `json:"tier_field"`
	OwnerField         string `json:"owner_field"` // holds an email or name

	RenewalWindowDays int `json:"renewal_window_days"`
	SilenceDays       int `json:"silence_days"`
	HistoryDays       int `json:"history_days"` // how far back the first ticket sync reaches

	// Tickets carrying any of these tags count as escalations.
	EscalationTags []string `json:"escalation_tags"`

	Weights HealthWeights `json:"weights"`

	// Alerts.
	AlertChannelID      string `json:"alert_channel_id"`
	AlertChannelName    string `json:"alert_channel_name"`
	HealthDropThreshold int    `json:"health_drop_threshold"` // points lost over 7 days
	AlertOnRenewal      bool   `json:"alert_on_renewal"`

	// Weekly digest DM to account owners.
	DigestEnabled bool   `json:"digest_enabled"`
	DigestWeekday string `json:"digest_weekday"` // e.g. "Monday"
	DigestTime    string `json:"digest_time"`    // "HH:MM" in DigestTimezone
	DigestTZ      string `json:"digest_timezone"`
}

// HealthWeights are points deducted (or added) per signal, each with a cap.
type HealthWeights struct {
	UrgentOpen       int `json:"urgent_open"`
	UrgentOpenCap    int `json:"urgent_open_cap"`
	SLABreach        int `json:"sla_breach"`
	SLABreachCap     int `json:"sla_breach_cap"`
	BadCSAT          int `json:"bad_csat"`
	BadCSATCap       int `json:"bad_csat_cap"`
	GoodCSAT         int `json:"good_csat"`
	GoodCSATCap      int `json:"good_csat_cap"`
	Escalation       int `json:"escalation"`
	EscalationCap    int `json:"escalation_cap"`
	VolumeSpike      int `json:"volume_spike"`
	Silence          int `json:"silence"`
	BacklogPerTicket int `json:"backlog_per_ticket"`
	BacklogCap       int `json:"backlog_cap"`
}

// DefaultCustomerSuccessSettings returns conservative defaults.
func DefaultCustomerSuccessSettings() CustomerSuccessSettings {
	return CustomerSuccessSettings{
		RenewalWindowDays:   90,
		SilenceDays:         60,
		HistoryDays:         180,
		HealthDropThreshold: 15,
		AlertOnRenewal:      true,
		DigestWeekday:       "Monday",
		DigestTime:          "08:30",
		DigestTZ:            "UTC",
		Weights:             DefaultHealthWeights(),
	}
}

// DefaultHealthWeights is the starting scoring model. Admins tune it in settings.
func DefaultHealthWeights() HealthWeights {
	return HealthWeights{
		UrgentOpen: 8, UrgentOpenCap: 24,
		SLABreach: 6, SLABreachCap: 24,
		BadCSAT: 10, BadCSATCap: 30,
		GoodCSAT: 2, GoodCSATCap: 10,
		Escalation: 8, EscalationCap: 24,
		VolumeSpike:      10,
		Silence:          10,
		BacklogPerTicket: 2, BacklogCap: 10,
	}
}

// LoadCustomerSuccessSettings reads settings, filling defaults for missing values.
func LoadCustomerSuccessSettings(get func(string) (string, error)) *CustomerSuccessSettings {
	s := DefaultCustomerSuccessSettings()
	raw, err := get(CfgCSSettings)
	if err != nil || strings.TrimSpace(raw) == "" {
		return &s
	}
	_ = json.Unmarshal([]byte(raw), &s)
	out := s.withDefaults()
	return &out
}

func (s *CustomerSuccessSettings) withDefaults() CustomerSuccessSettings {
	out := *s // work on a copy so the receiver is never modified
	d := DefaultCustomerSuccessSettings()
	if out.RenewalWindowDays <= 0 {
		out.RenewalWindowDays = d.RenewalWindowDays
	}
	if out.SilenceDays <= 0 {
		out.SilenceDays = d.SilenceDays
	}
	if out.HistoryDays <= 0 {
		out.HistoryDays = d.HistoryDays
	}
	if out.HealthDropThreshold <= 0 {
		out.HealthDropThreshold = d.HealthDropThreshold
	}
	if out.DigestWeekday == "" {
		out.DigestWeekday = d.DigestWeekday
	}
	if out.DigestTime == "" {
		out.DigestTime = d.DigestTime
	}
	if out.DigestTZ == "" {
		out.DigestTZ = d.DigestTZ
	}
	if out.Weights == (HealthWeights{}) {
		out.Weights = d.Weights
	}
	out.Version = csSettingsVersion
	var tags []string
	for _, t := range out.EscalationTags {
		if t = strings.TrimSpace(strings.ToLower(t)); t != "" {
			tags = append(tags, t)
		}
	}
	out.EscalationTags = tags
	return out
}

// JSON serializes the settings for storage.
func (s *CustomerSuccessSettings) JSON() string {
	b, _ := json.Marshal(s.withDefaults())
	return string(b)
}
