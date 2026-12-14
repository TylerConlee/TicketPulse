package services

import (
	"strconv"
	"strings"
	"time"
)

// CfgDisplayTimezone is the app-wide timezone for showing times in the web UI
// and Slack, and for deciding where a "day" starts (the daily alert log,
// "alerts today"). People can override it with the timezone on their profile.
const CfgDisplayTimezone = "display_timezone"

// cfgLegacyDailyLogTimezone was the daily alert log's own timezone before it
// became the app-wide display timezone. It is still read as a fallback so
// existing deployments keep their setting.
const cfgLegacyDailyLogTimezone = "daily_alert_log_timezone"

// TimezoneOption is one entry in a timezone picker.
type TimezoneOption struct {
	Name  string // IANA name stored in settings
	Label string
}

// CommonTimezones are offered in the timezone pickers. Any valid IANA name
// also works if set directly.
var CommonTimezones = []TimezoneOption{
	{"UTC", "UTC"},
	{"America/New_York", "Eastern (New York)"},
	{"America/Chicago", "Central (Chicago)"},
	{"America/Denver", "Mountain (Denver)"},
	{"America/Phoenix", "Arizona (Phoenix)"},
	{"America/Los_Angeles", "Pacific (Los Angeles)"},
	{"America/Anchorage", "Alaska (Anchorage)"},
	{"Pacific/Honolulu", "Hawaii (Honolulu)"},
	{"America/Toronto", "Eastern Canada (Toronto)"},
	{"America/Vancouver", "Pacific Canada (Vancouver)"},
	{"America/Sao_Paulo", "Brazil (São Paulo)"},
	{"Europe/London", "UK (London)"},
	{"Europe/Dublin", "Ireland (Dublin)"},
	{"Europe/Lisbon", "Portugal (Lisbon)"},
	{"Europe/Paris", "Central Europe (Paris)"},
	{"Europe/Berlin", "Central Europe (Berlin)"},
	{"Europe/Amsterdam", "Central Europe (Amsterdam)"},
	{"Europe/Madrid", "Central Europe (Madrid)"},
	{"Europe/Warsaw", "Central Europe (Warsaw)"},
	{"Europe/Kyiv", "Eastern Europe (Kyiv)"},
	{"Asia/Dubai", "Gulf (Dubai)"},
	{"Asia/Kolkata", "India (Kolkata)"},
	{"Asia/Singapore", "Singapore"},
	{"Asia/Shanghai", "China (Shanghai)"},
	{"Asia/Tokyo", "Japan (Tokyo)"},
	{"Australia/Sydney", "Eastern Australia (Sydney)"},
	{"Australia/Melbourne", "Eastern Australia (Melbourne)"},
	{"Pacific/Auckland", "New Zealand (Auckland)"},
}

// DisplayTimezoneName returns the configured app-wide display timezone, or
// "UTC" if none is set or the setting isn't a valid zone.
func DisplayTimezoneName(get func(string) (string, error)) string {
	for _, key := range []string{CfgDisplayTimezone, cfgLegacyDailyLogTimezone} {
		if v, err := get(key); err == nil {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			if _, err := time.LoadLocation(v); err == nil {
				return v
			}
		}
	}
	return "UTC"
}

// DisplayLocation returns where times should be shown for one person: their
// profile timezone if it's set and valid, otherwise the app-wide display
// timezone.
func DisplayLocation(get func(string) (string, error), userTZ string) *time.Location {
	if userTZ = strings.TrimSpace(userTZ); userTZ != "" {
		if loc, err := time.LoadLocation(userTZ); err == nil {
			return loc
		}
	}
	loc, err := time.LoadLocation(DisplayTimezoneName(get))
	if err != nil {
		return time.UTC
	}
	return loc
}

// slackDate renders t with Slack's date formatting, so each reader sees it in
// their own Slack timezone. fallback is shown by clients that can't format it.
func slackDate(t time.Time) string {
	return "<!date^" + strconv.FormatInt(t.Unix(), 10) + "^{date_short_pretty} at {time}|" + t.UTC().Format("2006-01-02 15:04 UTC") + ">"
}
