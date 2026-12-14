package models

import (
	"fmt"
	"strings"
	"time"
)

// DBTimeLayout is how TicketPulse writes timestamps to the database. It matches
// SQLite's CURRENT_TIMESTAMP, so values written from Go and values defaulted by
// SQLite sort and compare as the same kind of string. Stored times are always UTC.
const DBTimeLayout = "2006-01-02 15:04:05"

// Now returns the current time in UTC. Use it for anything that is stored or
// compared with stored values; never store time.Now() formatted in the
// server's local zone.
func Now() time.Time { return time.Now().UTC() }

// DBTime formats t, converted to UTC, for storage or for comparison with a
// stored timestamp column.
func DBTime(t time.Time) string { return t.UTC().Format(DBTimeLayout) }

// dbTimeLayouts are the forms a stored timestamp can come back in: our own
// layout, SQLite's, and what the SQLite drivers produce for time.Time values.
var dbTimeLayouts = []string{
	DBTimeLayout,
	time.RFC3339Nano,
	"2006-01-02T15:04:05Z",
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05.999999999 -0700 MST", // modernc.org/sqlite's default for time.Time
}

// ParseDBTime parses a stored timestamp. Values without a zone are UTC.
func ParseDBTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range dbTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", s)
}

// DayBounds returns the UTC start (inclusive) and end (exclusive) of a
// calendar day in loc, formatted for comparison with stored timestamps.
// day is "YYYY-MM-DD". "Yesterday in America/Los_Angeles" becomes a precise
// UTC range, including on daylight-saving change days (23 or 25 hours).
func DayBounds(day string, loc *time.Location) (start, end string, err error) {
	if loc == nil {
		loc = time.UTC
	}
	d, err := time.ParseInLocation("2006-01-02", day, loc)
	if err != nil {
		return "", "", fmt.Errorf("invalid day %q: %w", day, err)
	}
	return DBTime(d), DBTime(d.AddDate(0, 0, 1)), nil
}

// FormatInZone renders a stored timestamp in loc for display, for example
// "2026-12-14 09:41 PST". Values that can't be parsed are returned unchanged.
func FormatInZone(stored string, loc *time.Location) string {
	if stored == "" {
		return ""
	}
	t, err := ParseDBTime(stored)
	if err != nil {
		return stored
	}
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02 15:04 MST")
}
