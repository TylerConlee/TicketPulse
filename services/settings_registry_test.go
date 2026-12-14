package services

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSettingsDocumentsAreUniqueAndNormalize(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range SettingsDocuments() {
		assert.False(t, seen[d.Key], "duplicate settings key %s", d.Key)
		seen[d.Key] = true
		assert.NotEmpty(t, d.Title)
		assert.GreaterOrEqual(t, d.Version, 1)

		// An empty document normalizes to the defaults, stamped with the version.
		out, err := d.Normalize("{}")
		if d.Key == CfgSLAThresholds {
			assert.Error(t, err, "SLA thresholds need at least one tier")
			out, err = d.Normalize(`{"tier_minutes":[60,30]}`)
		}
		require.NoError(t, err, d.Key)
		var v struct {
			Version int `json:"version"`
		}
		require.NoError(t, json.Unmarshal([]byte(out), &v))
		assert.Equal(t, d.Version, v.Version, d.Key)

		// Documents from a newer TicketPulse are refused rather than half-read.
		_, err = d.Normalize(`{"version": 99}`)
		assert.ErrorContains(t, err, "newer than this TicketPulse supports")
	}
	assert.True(t, seen[CfgCSSettings])
	assert.True(t, seen[CfgSLAThresholds])
}

func TestStoredSettingsWithoutVersionStillLoad(t *testing.T) {
	// Documents saved before versioning have no "version" field.
	get := cfgGetter(map[string]string{
		CfgCSSettings:    `{"enabled":true,"renewal_window_days":45}`,
		CfgSLAThresholds: `{"tier_minutes":[90,20],"max_breach_age_hours":12}`,
	})
	cs := LoadCustomerSuccessSettings(get)
	assert.True(t, cs.Enabled)
	assert.Equal(t, 45, cs.RenewalWindowDays)
	sla := LoadSLAThresholdConfig(get)
	assert.Equal(t, []int{90, 20}, sla.TierMinutes)
	assert.Equal(t, 12, sla.MaxBreachAgeHours)

	d, ok := LookupSettingsDocument(CfgSLAThresholds)
	require.True(t, ok)
	out, err := d.Normalize(`{"tier_minutes":[20,90,90],"max_breach_age_hours":12}`)
	require.NoError(t, err)
	assert.JSONEq(t, `{"version":1,"tier_minutes":[90,20],"max_breach_age_hours":12}`, out)
}
