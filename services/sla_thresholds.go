package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CfgSLAThresholds stores the SLA alert tiers as JSON (see SLAThresholdConfig).
const CfgSLAThresholds = "sla_thresholds"

// slaThresholdsVersion is the current SLAThresholdConfig schema version.
const slaThresholdsVersion = 1

// SLAThresholdConfig is the admin-editable form of the SLA alert tiers.
type SLAThresholdConfig struct {
	// Version is the schema version the document was written with.
	Version int `json:"version,omitempty"`
	// TierMinutes are "time remaining" thresholds. A ticket alerts once as it
	// crosses into each tier; the tightest tier it is inside wins.
	TierMinutes []int `json:"tier_minutes"`
	// MaxBreachAgeHours stops alerting on breaches older than this.
	MaxBreachAgeHours int `json:"max_breach_age_hours"`
}

// DefaultSLAThresholdConfig matches TicketPulse's original hardcoded behavior.
func DefaultSLAThresholdConfig() SLAThresholdConfig {
	return SLAThresholdConfig{Version: slaThresholdsVersion, TierMinutes: []int{180, 120, 60, 30, 15}, MaxBreachAgeHours: 24}
}

// slaTierPalette runs from least to most urgent; the most urgent tier is always red.
var slaTierPalette = []string{"#2ECC71", "#1ABC9C", "#3498DB", "#F1C40F", "#FFA500", "#FF8C00", "#FF0000"}

// SLATier is a resolved threshold.
type SLATier struct {
	Within time.Duration
	Label  string
	Color  string
}

// SLAThresholds is the resolved, ready-to-match tier set.
type SLAThresholds struct {
	Tiers        []SLATier // sorted widest first
	MaxBreachAge time.Duration
}

// Normalize sorts, de-duplicates and validates the configuration.
func (c SLAThresholdConfig) Normalize() (SLAThresholdConfig, error) {
	seen := map[int]bool{}
	var tiers []int
	for _, m := range c.TierMinutes {
		if m <= 0 {
			return c, fmt.Errorf("thresholds must be positive minutes (got %d)", m)
		}
		if m > 60*24*14 {
			return c, fmt.Errorf("threshold %d minutes is longer than 14 days", m)
		}
		if !seen[m] {
			seen[m] = true
			tiers = append(tiers, m)
		}
	}
	if len(tiers) == 0 {
		return c, errors.New("at least one threshold is required")
	}
	if len(tiers) > len(slaTierPalette) {
		return c, fmt.Errorf("at most %d thresholds are supported", len(slaTierPalette))
	}
	sort.Sort(sort.Reverse(sort.IntSlice(tiers)))
	if c.MaxBreachAgeHours < 0 || c.MaxBreachAgeHours > 24*30 {
		return c, errors.New("breach cutoff must be between 0 and 720 hours")
	}
	return SLAThresholdConfig{Version: slaThresholdsVersion, TierMinutes: tiers, MaxBreachAgeHours: c.MaxBreachAgeHours}, nil
}

// JSON serializes the configuration for storage.
func (c SLAThresholdConfig) JSON() string {
	b, _ := json.Marshal(c)
	return string(b)
}

// Resolve turns the configuration into matchable tiers.
func (c SLAThresholdConfig) Resolve() SLAThresholds {
	norm, err := c.Normalize()
	if err != nil {
		norm, _ = DefaultSLAThresholdConfig().Normalize()
	}
	n := len(norm.TierMinutes)
	out := SLAThresholds{MaxBreachAge: time.Duration(norm.MaxBreachAgeHours) * time.Hour}
	for i, m := range norm.TierMinutes {
		out.Tiers = append(out.Tiers, SLATier{
			Within: time.Duration(m) * time.Minute,
			Label:  "Less than " + humanMinutes(m) + " remaining",
			Color:  slaTierPalette[len(slaTierPalette)-n+i],
		})
	}
	return out
}

// Match returns the tier for the time remaining, if any.
func (t SLAThresholds) Match(remaining time.Duration) (SLATier, bool) {
	var hit *SLATier
	for i := range t.Tiers {
		if remaining <= t.Tiers[i].Within {
			hit = &t.Tiers[i]
		}
	}
	if hit == nil {
		return SLATier{}, false
	}
	return *hit, true
}

// ParseTierList parses "180, 120, 60" or "3h, 2h, 30m" into minutes.
func ParseTierList(s string) ([]int, error) {
	var out []int
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		part = strings.TrimSpace(strings.ToLower(part))
		if part == "" {
			continue
		}
		if n, err := strconv.Atoi(part); err == nil {
			out = append(out, n)
			continue
		}
		d, err := time.ParseDuration(part)
		if err != nil {
			return nil, fmt.Errorf("can't read %q; use minutes (90) or durations (1h30m)", part)
		}
		out = append(out, int(d.Minutes()))
	}
	return out, nil
}

// FormatTierList renders tiers for the settings form.
func FormatTierList(minutes []int) string {
	parts := make([]string, len(minutes))
	for i, m := range minutes {
		parts[i] = strconv.Itoa(m)
	}
	return strings.Join(parts, ", ")
}

func humanMinutes(m int) string {
	switch {
	case m%(60*24) == 0:
		return plural(m/(60*24), "day")
	case m%60 == 0:
		return plural(m/60, "hour")
	case m > 60:
		return plural(m/60, "hour") + " " + plural(m%60, "minute")
	default:
		return plural(m, "minute")
	}
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}

// LoadSLAThresholdConfig reads the stored configuration, falling back to defaults.
func LoadSLAThresholdConfig(get func(string) (string, error)) SLAThresholdConfig {
	raw, err := get(CfgSLAThresholds)
	if err != nil || strings.TrimSpace(raw) == "" {
		return DefaultSLAThresholdConfig()
	}
	var c SLAThresholdConfig
	if json.Unmarshal([]byte(raw), &c) != nil {
		return DefaultSLAThresholdConfig()
	}
	if norm, err := c.Normalize(); err == nil {
		return norm
	}
	return DefaultSLAThresholdConfig()
}

// Active thresholds used by SlaConditionMatches. Refreshed at the start of every
// polling cycle so settings changes take effect without a restart.
var (
	activeSLAMu         sync.RWMutex
	activeSLAThresholds = DefaultSLAThresholdConfig().Resolve()
)

// SetActiveSLAThresholds installs the thresholds used for SLA alerting.
func SetActiveSLAThresholds(t SLAThresholds) {
	activeSLAMu.Lock()
	activeSLAThresholds = t
	activeSLAMu.Unlock()
}

// ActiveSLAThresholds returns the thresholds currently used for alerting.
func ActiveSLAThresholds() SLAThresholds {
	activeSLAMu.RLock()
	defer activeSLAMu.RUnlock()
	return activeSLAThresholds
}
