package models

import (
	"github.com/TylerConlee/TicketPulse/db"
)

// SkipReasonDescriptions explains each skip reason in plain words for the UI.
var SkipReasonDescriptions = map[string]string{
	SkipReasonSLADuplicate:           "Already alerted for this SLA tier",
	SkipReasonNewTicketOutsideWindow: "Ticket wasn't created in the last 5 minutes",
	SkipReasonUpdateNoEndUserComment: "Update wasn't a new public comment from the customer",
	SkipReasonUpdateNotModified:      "Ticket not updated since the last poll",
	SkipReasonSLAMetricMismatch:      "SLA metric doesn't match the rule (reply vs. resolution)",
	SkipReasonSLAStageInactive:       "SLA metric is paused or already fulfilled",
}

// ReasonCount is a skip reason with its count.
type ReasonCount struct {
	Reason      string `db:"skip_reason"`
	Count       int    `db:"cnt"`
	Description string `db:"-"`
}

// SkippedAlertRow is a skipped alert joined with its user.
type SkippedAlertRow struct {
	SkippedAlert
	UserEmail   string `db:"user_email"`
	Description string `db:"-"`
}

// GetSkippedAlertReasonCounts counts skipped alerts by reason over the last N days.
func GetSkippedAlertReasonCounts(database db.Database, days int) ([]ReasonCount, error) {
	var rows []ReasonCount
	err := database.Select(&rows, `
		SELECT skip_reason, COUNT(*) AS cnt FROM skipped_alerts
		WHERE created_at >= datetime('now', ?)
		GROUP BY skip_reason ORDER BY cnt DESC`, sqliteDaysAgo(days))
	for i := range rows {
		rows[i].Description = SkipReasonDescriptions[rows[i].Reason]
	}
	return rows, err
}

// GetRecentSkippedAlerts lists skipped alerts, newest first, optionally filtered by
// reason and/or ticket.
func GetRecentSkippedAlerts(database db.Database, reason string, ticketID int64, limit, offset int) ([]SkippedAlertRow, int, error) {
	where := "WHERE 1=1"
	var args []interface{}
	if reason != "" {
		where += " AND s.skip_reason = ?"
		args = append(args, reason)
	}
	if ticketID > 0 {
		where += " AND s.ticket_id = ?"
		args = append(args, ticketID)
	}

	var total int
	if err := database.Get(&total, "SELECT COUNT(*) FROM skipped_alerts s "+where, args...); err != nil {
		return nil, 0, err
	}

	var rows []SkippedAlertRow
	err := database.Select(&rows, `
		SELECT s.id, s.ticket_id, s.user_id, s.tag, s.alert_type, s.skip_reason,
		       COALESCE(s.metric_type, '') AS metric_type, COALESCE(s.label, '') AS label,
		       s.created_at, COALESCE(u.email, '') AS user_email
		FROM skipped_alerts s LEFT JOIN users u ON u.id = s.user_id
		`+where+` ORDER BY s.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	for i := range rows {
		rows[i].Description = SkipReasonDescriptions[rows[i].SkipReason]
	}
	return rows, total, err
}

// AckRow is an acknowledgment joined with the alert it answered.
type AckRow struct {
	TicketID       int64   `db:"ticket_id"`
	SlackUserName  string  `db:"slack_user_name"`
	AcknowledgedAt string  `db:"acknowledged_at"`
	AlertType      string  `db:"alert_type"`
	Tag            string  `db:"tag"`
	SecondsToAck   float64 `db:"seconds_to_ack"`
}

// GetRecentAcknowledgments lists Slack acknowledgments, newest first.
func GetRecentAcknowledgments(database db.Database, limit int) ([]AckRow, error) {
	var rows []AckRow
	err := database.Select(&rows, `
		SELECT ak.ticket_id, ak.slack_user_name, ak.acknowledged_at,
		       COALESCE(al.alert_type, '') AS alert_type, COALESCE(al.tag, '') AS tag,
		       COALESCE((julianday(ak.acknowledged_at) - julianday(al.timestamp)) * 86400, -1) AS seconds_to_ack
		FROM acknowledgment_logs ak LEFT JOIN alert_logs al ON al.id = ak.alert_log_id
		ORDER BY ak.id DESC LIMIT ?`, limit)
	return rows, err
}

// AckLeader summarizes acknowledgments per person.
type AckLeader struct {
	SlackUserName string  `db:"slack_user_name"`
	Count         int     `db:"cnt"`
	AvgSeconds    float64 `db:"avg_seconds"`
}

// GetAcknowledgmentLeaders summarizes acknowledgments per person over N days.
func GetAcknowledgmentLeaders(database db.Database, days int) ([]AckLeader, error) {
	var rows []AckLeader
	err := database.Select(&rows, `
		SELECT ak.slack_user_name, COUNT(*) AS cnt,
		       COALESCE(AVG(CASE WHEN al.id IS NOT NULL
		           THEN (julianday(ak.acknowledged_at) - julianday(al.timestamp)) * 86400 END), 0) AS avg_seconds
		FROM acknowledgment_logs ak LEFT JOIN alert_logs al ON al.id = ak.alert_log_id
		WHERE ak.acknowledged_at >= datetime('now', ?)
		GROUP BY ak.slack_user_name ORDER BY cnt DESC`, sqliteDaysAgo(days))
	return rows, err
}

// AlertVolume is alerts sent per type over a window.
type AlertVolume struct {
	AlertType string `db:"alert_type"`
	Count     int    `db:"cnt"`
}

// GetAlertVolumeByType counts sent alerts by type over N days.
func GetAlertVolumeByType(database db.Database, days int) ([]AlertVolume, error) {
	var rows []AlertVolume
	err := database.Select(&rows, `
		SELECT alert_type, COUNT(*) AS cnt FROM alert_logs
		WHERE timestamp >= datetime('now', ?) GROUP BY alert_type ORDER BY cnt DESC`, sqliteDaysAgo(days))
	return rows, err
}

func sqliteDaysAgo(days int) string {
	if days <= 0 {
		days = 7
	}
	return "-" + itoa(days) + " days"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
