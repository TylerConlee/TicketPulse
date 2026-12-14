package db

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openLegacyTestDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "legacy.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })
	_, err = d.Exec(`CREATE TABLE alert_logs (id INTEGER PRIMARY KEY, timestamp DATETIME NOT NULL);
		CREATE TABLE data_migrations (name TEXT PRIMARY KEY, applied_at DATETIME DEFAULT CURRENT_TIMESTAMP, detail TEXT);`)
	require.NoError(t, err)
	return d
}

func alertTimestamps(t *testing.T, d *sql.DB) []string {
	t.Helper()
	rows, err := d.Query(`SELECT CAST(timestamp AS TEXT) FROM alert_logs ORDER BY id`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s))
		out = append(out, s)
	}
	return out
}

func TestConvertLegacyAlertTimestamps(t *testing.T) {
	d := openLegacyTestDB(t)
	la, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO alert_logs (id, timestamp) VALUES
		(1, '2026-12-14 09:30:00'),  -- PST, UTC-8
		(2, '2026-07-01 23:15:00'),  -- PDT, UTC-7, crosses midnight
		(3, '2026-12-14T17:30:00Z')  -- already zoned: left alone`)
	require.NoError(t, err)

	require.NoError(t, convertLegacyAlertTimestamps(d, la, "test"))
	got := alertTimestamps(t, d)
	assert.Equal(t, "2026-12-14 17:30:00", got[0])
	assert.Equal(t, "2026-07-02 06:15:00", got[1])
	assert.Equal(t, "2026-12-14T17:30:00Z", got[2])

	// Runs once: a second pass must not shift the rows again.
	require.NoError(t, convertLegacyAlertTimestamps(d, la, "test"))
	assert.Equal(t, got, alertTimestamps(t, d))

	var detail string
	require.NoError(t, d.QueryRow(`SELECT detail FROM data_migrations WHERE name = ?`, utcAlertTimestampsMigration).Scan(&detail))
	assert.Contains(t, detail, "converted 2 alert timestamps")
}

func TestConvertLegacyAlertTimestampsUTCServer(t *testing.T) {
	d := openLegacyTestDB(t)
	_, err := d.Exec(`INSERT INTO alert_logs (id, timestamp) VALUES (1, '2026-12-14 09:30:00')`)
	require.NoError(t, err)
	require.NoError(t, convertLegacyAlertTimestamps(d, time.UTC, "test"))
	assert.Equal(t, []string{"2026-12-14 09:30:00"}, alertTimestamps(t, d))
}

func TestLegacyTimezone(t *testing.T) {
	t.Setenv("LEGACY_TIMEZONE", "Asia/Kolkata")
	loc, _, err := legacyTimezone()
	require.NoError(t, err)
	assert.Equal(t, "Asia/Kolkata", loc.String())

	t.Setenv("LEGACY_TIMEZONE", "Not/AZone")
	_, _, err = legacyTimezone()
	assert.Error(t, err)

	// TZ set to a zone the system has no data for: earlier builds ran in UTC.
	t.Setenv("LEGACY_TIMEZONE", "")
	t.Setenv("ZONEINFO", t.TempDir())
	t.Setenv("TZ", "Mars/Olympus_Mons")
	loc, src, err := legacyTimezone()
	require.NoError(t, err)
	assert.Equal(t, time.UTC, loc)
	assert.Contains(t, src, "no zone data")

	t.Setenv("TZ", "UTC")
	loc, _, err = legacyTimezone()
	require.NoError(t, err)
	assert.Equal(t, time.UTC, loc)
}
