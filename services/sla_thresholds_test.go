package services

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultThresholdsMatchLegacyBehavior(t *testing.T) {
	th := DefaultSLAThresholdConfig().Resolve()
	cases := []struct {
		remaining time.Duration
		label     string
		color     string
		ok        bool
	}{
		{4 * time.Hour, "", "", false},
		{150 * time.Minute, "Less than 3 hours remaining", "#3498DB", true},
		{90 * time.Minute, "Less than 2 hours remaining", "#F1C40F", true},
		{45 * time.Minute, "Less than 1 hour remaining", "#FFA500", true},
		{20 * time.Minute, "Less than 30 minutes remaining", "#FF8C00", true},
		{5 * time.Minute, "Less than 15 minutes remaining", "#FF0000", true},
	}
	for _, c := range cases {
		tier, ok := th.Match(c.remaining)
		assert.Equal(t, c.ok, ok, c.remaining.String())
		assert.Equal(t, c.label, tier.Label, c.remaining.String())
		assert.Equal(t, c.color, tier.Color, c.remaining.String())
	}
	assert.Equal(t, 24*time.Hour, th.MaxBreachAge)
}

func TestCustomThresholds(t *testing.T) {
	th := SLAThresholdConfig{TierMinutes: []int{30, 240, 90, 30}, MaxBreachAgeHours: 4}.Resolve()
	require.Len(t, th.Tiers, 3, "duplicates removed")
	assert.Equal(t, "Less than 4 hours remaining", th.Tiers[0].Label)
	assert.Equal(t, "Less than 1 hour 30 minutes remaining", th.Tiers[1].Label)
	assert.Equal(t, "#FF0000", th.Tiers[2].Color, "tightest tier is red")

	tier, ok := th.Match(100 * time.Minute)
	require.True(t, ok)
	assert.Equal(t, "Less than 4 hours remaining", tier.Label)
}

func TestCustomThresholdsDriveSlaConditionMatches(t *testing.T) {
	defer SetActiveSLAThresholds(DefaultSLAThresholdConfig().Resolve())
	SetActiveSLAThresholds(SLAThresholdConfig{TierMinutes: []int{480}, MaxBreachAgeHours: 1}.Resolve())

	label, _, metricType, ok := SlaConditionMatches(&SLAPolicyMetric{Metric: "first_reply_time", Stage: "active", BreachAt: time.Now().Add(5 * time.Hour)})
	require.True(t, ok)
	assert.Equal(t, "Less than 8 hours remaining", label)
	assert.Equal(t, MetricTypeReply, metricType)

	_, _, _, ok = SlaConditionMatches(&SLAPolicyMetric{Metric: "first_reply_time", Stage: "active", BreachAt: time.Now().Add(-2 * time.Hour)})
	assert.False(t, ok, "breach older than the 1h cutoff is ignored")
}

func TestNormalizeRejectsBadInput(t *testing.T) {
	_, err := SLAThresholdConfig{TierMinutes: []int{}}.Normalize()
	assert.Error(t, err)
	_, err = SLAThresholdConfig{TierMinutes: []int{-5}}.Normalize()
	assert.Error(t, err)
	_, err = SLAThresholdConfig{TierMinutes: []int{1, 2, 3, 4, 5, 6, 7, 8}}.Normalize()
	assert.Error(t, err)
	_, err = SLAThresholdConfig{TierMinutes: []int{60}, MaxBreachAgeHours: 9999}.Normalize()
	assert.Error(t, err)
}

func TestParseTierList(t *testing.T) {
	got, err := ParseTierList("4h, 90m 30;15")
	require.NoError(t, err)
	assert.Equal(t, []int{240, 90, 30, 15}, got)
	_, err = ParseTierList("soon")
	assert.Error(t, err)
}

func TestLoadSLAThresholdConfigFallsBack(t *testing.T) {
	get := func(v string) func(string) (string, error) {
		return func(string) (string, error) { return v, nil }
	}
	assert.Equal(t, DefaultSLAThresholdConfig(), LoadSLAThresholdConfig(get("")))
	assert.Equal(t, DefaultSLAThresholdConfig(), LoadSLAThresholdConfig(get("not json")))
	assert.Equal(t, DefaultSLAThresholdConfig(), LoadSLAThresholdConfig(get(`{"tier_minutes":[-1]}`)))
	assert.Equal(t, []int{60, 10}, LoadSLAThresholdConfig(get(`{"tier_minutes":[10,60],"max_breach_age_hours":2}`)).TierMinutes)
}
