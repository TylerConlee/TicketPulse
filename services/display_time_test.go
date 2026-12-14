package services

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func cfgGetter(m map[string]string) func(string) (string, error) {
	return func(k string) (string, error) {
		if v, ok := m[k]; ok {
			return v, nil
		}
		return "", errors.New("not set")
	}
}

func TestDisplayTimezoneName(t *testing.T) {
	assert.Equal(t, "UTC", DisplayTimezoneName(cfgGetter(nil)))
	// The daily alert log's old setting still counts until display_timezone is set.
	assert.Equal(t, "Europe/Berlin", DisplayTimezoneName(cfgGetter(map[string]string{cfgLegacyDailyLogTimezone: "Europe/Berlin"})))
	assert.Equal(t, "Asia/Kolkata", DisplayTimezoneName(cfgGetter(map[string]string{
		CfgDisplayTimezone: "Asia/Kolkata", cfgLegacyDailyLogTimezone: "Europe/Berlin"})))
	assert.Equal(t, "UTC", DisplayTimezoneName(cfgGetter(map[string]string{CfgDisplayTimezone: "Not/AZone"})))
}

func TestDisplayLocationUserOverride(t *testing.T) {
	get := cfgGetter(map[string]string{CfgDisplayTimezone: "Europe/Berlin"})
	assert.Equal(t, "America/Denver", DisplayLocation(get, "America/Denver").String())
	assert.Equal(t, "Europe/Berlin", DisplayLocation(get, "").String())
	assert.Equal(t, "Europe/Berlin", DisplayLocation(get, "bogus").String())
}

func TestSlackDate(t *testing.T) {
	ts := time.Date(2026, 12, 14, 17, 30, 0, 0, time.UTC)
	got := slackDate(ts)
	assert.True(t, strings.HasPrefix(got, "<!date^1797269400^"), got)
	assert.True(t, strings.HasSuffix(got, "|2026-12-14 17:30 UTC>"), got)
}

func TestCommonTimezonesLoad(t *testing.T) {
	for _, tz := range CommonTimezones {
		_, err := time.LoadLocation(tz.Name)
		assert.NoError(t, err, tz.Name)
	}
}
