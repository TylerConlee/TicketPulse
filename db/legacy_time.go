package db

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const utcAlertTimestampsMigration = "utc_alert_timestamps"

// legacyTimeLayout is how alert_logs.timestamp was written before 009: the
// server's local time with no zone.
const legacyTimeLayout = "2006-01-02 15:04:05"

// legacyTimezone works out which zone old alert timestamps were written in.
//
//   - LEGACY_TIMEZONE, if set, always wins (for servers whose zone changed).
//   - Otherwise the zone the previous build would have used: TZ or
//     /etc/localtime, but only if the system had zone data for it. Builds before
//     this one did not embed zone data, so a container with TZ set but no
//     zoneinfo files (such as the Alpine image) ran in UTC.
func legacyTimezone() (*time.Location, string, error) {
	if name := strings.TrimSpace(os.Getenv("LEGACY_TIMEZONE")); name != "" {
		loc, err := time.LoadLocation(name)
		if err != nil {
			return nil, "", fmt.Errorf("LEGACY_TIMEZONE %q is not a valid timezone: %w", name, err)
		}
		return loc, "LEGACY_TIMEZONE=" + name, nil
	}
	tz, set := os.LookupEnv("TZ")
	tz = strings.TrimPrefix(tz, ":")
	switch {
	case set && (tz == "" || tz == "UTC" || tz == "UTC0"):
		return time.UTC, "TZ=" + tz, nil
	case set:
		if !systemZoneExists(tz) {
			return time.UTC, "TZ=" + tz + " (no zone data on this system, so earlier builds ran in UTC)", nil
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return time.UTC, "TZ=" + tz + " (unreadable, treated as UTC)", nil
		}
		return loc, "TZ=" + tz, nil
	default:
		if _, err := os.Stat("/etc/localtime"); err != nil {
			return time.UTC, "no TZ and no /etc/localtime", nil
		}
		return time.Local, "/etc/localtime (" + time.Local.String() + ")", nil
	}
}

func systemZoneExists(name string) bool {
	if filepath.IsAbs(name) {
		_, err := os.Stat(name)
		return err == nil
	}
	dirs := []string{"/usr/share/zoneinfo", "/usr/share/lib/zoneinfo", "/usr/lib/locale/TZ", "/etc/zoneinfo"}
	if zi := os.Getenv("ZONEINFO"); zi != "" {
		dirs = append([]string{zi}, dirs...)
	}
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, name)); err == nil {
			return true
		}
	}
	return false
}

// convertLegacyAlertTimestamps rewrites alert_logs.timestamp from the zone the
// server used to run in to UTC, once. Every other timestamp column already
// defaulted to SQLite's CURRENT_TIMESTAMP, which is UTC.
func convertLegacyAlertTimestamps(db *sql.DB, loc *time.Location, source string) error {
	var done int
	if err := db.QueryRow(`SELECT COUNT(*) FROM data_migrations WHERE name = ?`, utcAlertTimestampsMigration).Scan(&done); err != nil {
		return err
	}
	if done > 0 {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// CAST reads the stored text; drivers otherwise parse DATETIME columns and
	// present zone-less values as if they were already UTC.
	rows, err := tx.Query(`SELECT id, CAST(timestamp AS TEXT) FROM alert_logs`)
	if err != nil {
		return err
	}
	type change struct {
		id int64
		ts string
	}
	var changes []change
	for rows.Next() {
		var id int64
		var ts string
		if err := rows.Scan(&id, &ts); err != nil {
			_ = rows.Close()
			return err
		}
		t, err := time.ParseInLocation(legacyTimeLayout, strings.TrimSpace(ts), loc)
		if err != nil {
			continue // already zoned or not in the legacy layout; leave it
		}
		if utc := t.UTC().Format(legacyTimeLayout); utc != ts {
			changes = append(changes, change{id, utc})
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, c := range changes {
		if _, err := tx.Exec(`UPDATE alert_logs SET timestamp = ? WHERE id = ?`, c.ts, c.id); err != nil {
			return err
		}
	}
	detail := fmt.Sprintf("converted %d alert timestamps to UTC from %s", len(changes), source)
	if _, err := tx.Exec(`INSERT INTO data_migrations (name, detail) VALUES (?, ?)`, utcAlertTimestampsMigration, detail); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("Data migration %s: %s", utcAlertTimestampsMigration, detail)
	return nil
}

// runDataMigrations runs the one-time Go data conversions after the schema
// migrations.
func runDataMigrations(db *sql.DB) error {
	loc, source, err := legacyTimezone()
	if err != nil {
		return err
	}
	return convertLegacyAlertTimestamps(db, loc, source)
}
