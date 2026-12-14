package models

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/jmoiron/sqlx"
)

// SQLiteTime is the timestamp format used for CS tables (UTC).
const SQLiteTime = "2006-01-02 15:04:05"

func sqlTime(t time.Time) string { return t.UTC().Format(SQLiteTime) }

// CSOrg is an organization snapshot synced from Zendesk.
type CSOrg struct {
	OrgID            int64   `db:"org_id"`
	Name             string  `db:"name"`
	Tags             string  `db:"tags"`
	RenewalDate      string  `db:"renewal_date"`
	ContractValue    float64 `db:"contract_value"`
	Tier             string  `db:"tier"`
	OwnerRef         string  `db:"owner_ref"`
	ZendeskUpdatedAt string  `db:"zendesk_updated_at"`
}

// inTx runs fn in one transaction: a page of hundreds of upserts then costs
// one commit (and one fsync) instead of one per row.
func inTx(ctx context.Context, database db.Database, fn func(tx *sqlx.Tx) error) error {
	tx, err := database.GetDB().BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// UpsertCSOrgs stores organization snapshots.
func UpsertCSOrgs(ctx context.Context, database db.Database, orgs []CSOrg) error {
	return inTx(ctx, database, func(tx *sqlx.Tx) error {
		return upsertCSOrgs(ctx, tx, orgs)
	})
}

func upsertCSOrgs(ctx context.Context, tx *sqlx.Tx, orgs []CSOrg) error {
	for _, o := range orgs {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO cs_orgs (org_id, name, tags, renewal_date, contract_value, tier, owner_ref, zendesk_updated_at, synced_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(org_id) DO UPDATE SET name=excluded.name, tags=excluded.tags, renewal_date=excluded.renewal_date,
				contract_value=excluded.contract_value, tier=excluded.tier, owner_ref=excluded.owner_ref,
				zendesk_updated_at=excluded.zendesk_updated_at, synced_at=CURRENT_TIMESTAMP`,
			o.OrgID, o.Name, o.Tags, o.RenewalDate, o.ContractValue, o.Tier, o.OwnerRef, o.ZendeskUpdatedAt)
		if err != nil {
			return err
		}
	}
	return nil
}

// TicketFact is ticket metadata used for health scoring.
type TicketFact struct {
	TicketID  int64
	OrgID     int64 // 0 = no organization
	Status    string
	Priority  string
	CSAT      string // good, bad, offered, unoffered, or ""
	Tags      []string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// UpsertTicketFacts stores ticket metadata and returns the IDs that were new.
func UpsertTicketFacts(ctx context.Context, database db.Database, facts []TicketFact) (map[int64]bool, error) {
	created := map[int64]bool{}
	err := inTx(ctx, database, func(tx *sqlx.Tx) error {
		var err error
		created, err = upsertTicketFacts(ctx, tx, facts)
		return err
	})
	return created, err
}

func upsertTicketFacts(ctx context.Context, tx *sqlx.Tx, facts []TicketFact) (map[int64]bool, error) {
	created := map[int64]bool{}
	for i := range facts {
		f := &facts[i]
		var exists int
		_ = tx.QueryRowContext(ctx, "SELECT 1 FROM cs_ticket_facts WHERE ticket_id = ?", f.TicketID).Scan(&exists)
		var org interface{}
		if f.OrgID != 0 {
			org = f.OrgID
		}
		tags := ""
		if len(f.Tags) > 0 {
			tags = " " + strings.ToLower(strings.Join(f.Tags, " ")) + " "
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO cs_ticket_facts (ticket_id, org_id, status, priority, csat, tags, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(ticket_id) DO UPDATE SET org_id=excluded.org_id, status=excluded.status, priority=excluded.priority,
				csat=excluded.csat, tags=excluded.tags, updated_at=excluded.updated_at`,
			f.TicketID, org, f.Status, f.Priority, f.CSAT, tags, sqlTime(f.CreatedAt), sqlTime(f.UpdatedAt))
		if err != nil {
			return created, err
		}
		if exists == 0 {
			created[f.TicketID] = true
		}
	}
	return created, nil
}

// RecordSLABreach logs an SLA breach once per ticket/metric/breach time.
func RecordSLABreach(ctx context.Context, database db.Database, ticketID int64, metric string, breachAt time.Time) error {
	_, err := database.ExecContext(ctx,
		`INSERT OR IGNORE INTO cs_sla_breaches (ticket_id, metric, breach_at) VALUES (?, ?, ?)`,
		ticketID, metric, sqlTime(breachAt))
	return err
}

// OrgActivity is aggregated ticket activity for one organization.
type OrgActivity struct {
	OrgID            int64          `db:"org_id"`
	OpenTickets      int            `db:"open_tickets"`
	UrgentOpen       int            `db:"urgent_open"`
	EscalatedOpen    int            `db:"escalated_open"`
	GoodCSAT90d      int            `db:"good_csat"`
	BadCSAT90d       int            `db:"bad_csat"`
	Tickets30d       int            `db:"tickets_30d"`
	Tickets90dBefore int            `db:"tickets_prior"`
	TotalTickets     int            `db:"total_tickets"`
	LastTicketAt     sql.NullString `db:"last_ticket_at"`
	SLABreaches30d   int            `db:"-"`
}

// GetOrgActivity aggregates ticket facts per organization as of now.
func GetOrgActivity(ctx context.Context, database db.Database, now time.Time, escalationTags []string) (map[int64]*OrgActivity, error) {
	return getOrgActivity(ctx, database, now, escalationTags, 0)
}

// GetOrgActivityFor aggregates one organization's ticket facts.
func GetOrgActivityFor(ctx context.Context, database db.Database, now time.Time, escalationTags []string, orgID int64) (*OrgActivity, error) {
	m, err := getOrgActivity(ctx, database, now, escalationTags, orgID)
	if err != nil {
		return nil, err
	}
	if a, ok := m[orgID]; ok {
		return a, nil
	}
	return &OrgActivity{OrgID: orgID}, nil
}

func getOrgActivity(ctx context.Context, database db.Database, now time.Time, escalationTags []string, onlyOrg int64) (map[int64]*OrgActivity, error) {
	escalated := "0"
	var args []interface{}
	if len(escalationTags) > 0 {
		var parts []string
		for _, t := range escalationTags {
			parts = append(parts, "tags LIKE ?")
			args = append(args, "% "+strings.ToLower(t)+" %")
		}
		escalated = "(" + strings.Join(parts, " OR ") + ")"
	}
	d30, d90, d120 := sqlTime(now.AddDate(0, 0, -30)), sqlTime(now.AddDate(0, 0, -90)), sqlTime(now.AddDate(0, 0, -120))
	query := `
		SELECT org_id,
			SUM(CASE WHEN status IN ('new','open','pending','hold') THEN 1 ELSE 0 END) AS open_tickets,
			SUM(CASE WHEN status IN ('new','open','pending','hold') AND priority IN ('high','urgent') THEN 1 ELSE 0 END) AS urgent_open,
			SUM(CASE WHEN status IN ('new','open','pending','hold') AND ` + escalated + ` THEN 1 ELSE 0 END) AS escalated_open,
			SUM(CASE WHEN csat = 'good' AND updated_at >= ? THEN 1 ELSE 0 END) AS good_csat,
			SUM(CASE WHEN csat = 'bad' AND updated_at >= ? THEN 1 ELSE 0 END) AS bad_csat,
			SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END) AS tickets_30d,
			SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END) AS tickets_prior,
			COUNT(*) AS total_tickets,
			MAX(created_at) AS last_ticket_at
		FROM cs_ticket_facts WHERE org_id IS NOT NULL AND (? = 0 OR org_id = ?) GROUP BY org_id`
	args = append(args, d90, d90, d30, d120, d30, onlyOrg, onlyOrg)

	var rows []OrgActivity
	if err := database.Select(&rows, query, args...); err != nil {
		return nil, err
	}
	out := make(map[int64]*OrgActivity, len(rows))
	for i := range rows {
		out[rows[i].OrgID] = &rows[i]
	}

	var breaches []struct {
		OrgID int64 `db:"org_id"`
		N     int   `db:"n"`
	}
	if err := database.Select(&breaches, `
		SELECT f.org_id AS org_id, COUNT(*) AS n FROM cs_sla_breaches b
		JOIN cs_ticket_facts f ON f.ticket_id = b.ticket_id
		WHERE f.org_id IS NOT NULL AND (? = 0 OR f.org_id = ?) AND b.breach_at >= ? AND b.breach_at <= ?
		GROUP BY f.org_id`, onlyOrg, onlyOrg, d30, sqlTime(now)); err != nil {
		return nil, err
	}
	for _, b := range breaches {
		if a, ok := out[b.OrgID]; ok {
			a.SLABreaches30d = b.N
		} else {
			out[b.OrgID] = &OrgActivity{OrgID: b.OrgID, SLABreaches30d: b.N}
		}
	}
	return out, nil
}

// CSAccountRow is an account as listed in the UI.
type CSAccountRow struct {
	CSOrg
	Watched          bool           `db:"watched"`
	WatchChannelID   string         `db:"watch_channel_id"`
	WatchChannelName string         `db:"watch_channel_name"`
	OwnerUserID      sql.NullInt64  `db:"owner_user_id"`
	OwnerUserEmail   sql.NullString `db:"owner_user_email"`
	OwnerUserName    sql.NullString `db:"owner_user_name"`
	Score            sql.NullInt64  `db:"score"`
	Band             sql.NullString `db:"band"`
	SnapshotDate     sql.NullString `db:"snapshot_date"`
}

const csAccountSelect = `
	SELECT o.org_id, o.name, o.tags, o.renewal_date, o.contract_value, o.tier, o.owner_ref, o.zendesk_updated_at,
		COALESCE(s.watched, 0) AS watched, COALESCE(s.watch_channel_id, '') AS watch_channel_id,
		COALESCE(s.watch_channel_name, '') AS watch_channel_name, s.owner_user_id,
		u.email AS owner_user_email, u.name AS owner_user_name,
		h.score, h.band, h.snapshot_date
	FROM cs_orgs o
	LEFT JOIN cs_org_settings s ON s.org_id = o.org_id
	LEFT JOIN users u ON u.id = s.owner_user_id
	LEFT JOIN cs_health_snapshots h ON h.org_id = o.org_id
		AND h.snapshot_date = (SELECT MAX(snapshot_date) FROM cs_health_snapshots WHERE org_id = o.org_id)`

// ListCSAccounts returns every synced organization with its latest health.
func ListCSAccounts(ctx context.Context, database db.Database) ([]CSAccountRow, error) {
	var rows []CSAccountRow
	err := database.Select(&rows, csAccountSelect+" ORDER BY o.name COLLATE NOCASE")
	return rows, err
}

// GetCSAccount returns one account.
func GetCSAccount(ctx context.Context, database db.Database, orgID int64) (*CSAccountRow, error) {
	var row CSAccountRow
	if err := database.Get(&row, csAccountSelect+" WHERE o.org_id = ?", orgID); err != nil {
		return nil, err
	}
	return &row, nil
}

func ensureOrgSettings(ctx context.Context, database db.Database, orgID int64) error {
	_, err := database.ExecContext(ctx, `INSERT OR IGNORE INTO cs_org_settings (org_id) VALUES (?)`, orgID)
	return err
}

// SetAccountWatch sets whether an account is watched and where its alerts go.
func SetAccountWatch(ctx context.Context, database db.Database, orgID int64, watched bool, channelID, channelName string) error {
	if err := ensureOrgSettings(ctx, database, orgID); err != nil {
		return err
	}
	_, err := database.ExecContext(ctx, `UPDATE cs_org_settings SET watched = ?, watch_channel_id = ?, watch_channel_name = ?,
		updated_at = CURRENT_TIMESTAMP WHERE org_id = ?`, watched, channelID, channelName, orgID)
	return err
}

// SetAccountOwner assigns a TicketPulse user as the account owner (nil clears).
func SetAccountOwner(ctx context.Context, database db.Database, orgID int64, userID *int) error {
	if err := ensureOrgSettings(ctx, database, orgID); err != nil {
		return err
	}
	var v interface{}
	if userID != nil {
		v = *userID
	}
	_, err := database.ExecContext(ctx, `UPDATE cs_org_settings SET owner_user_id = ?, updated_at = CURRENT_TIMESTAMP WHERE org_id = ?`, v, orgID)
	return err
}

// HealthSnapshot is one account's score for a day.
type HealthSnapshot struct {
	OrgID int64
	Score int
	Band  string
}

// SaveHealthSnapshots stores many accounts' scores for a day in one transaction.
func SaveHealthSnapshots(ctx context.Context, database db.Database, date time.Time, snaps []HealthSnapshot) error {
	return inTx(ctx, database, func(tx *sqlx.Tx) error {
		for _, sn := range snaps {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO cs_health_snapshots (org_id, snapshot_date, score, band) VALUES (?, ?, ?, ?)
				ON CONFLICT(org_id, snapshot_date) DO UPDATE SET score=excluded.score, band=excluded.band`,
				sn.OrgID, date.Format("2006-01-02"), sn.Score, sn.Band); err != nil {
				return err
			}
		}
		return nil
	})
}

// HealthPoint is one day of an account's health history.
type HealthPoint struct {
	Date  string `db:"snapshot_date"`
	Score int    `db:"score"`
	Band  string `db:"band"`
}

// GetHealthHistory returns daily scores since a date (oldest first).
func GetHealthHistory(ctx context.Context, database db.Database, orgID int64, since time.Time) ([]HealthPoint, error) {
	var rows []HealthPoint
	err := database.Select(&rows, `SELECT strftime('%Y-%m-%d', snapshot_date) AS snapshot_date, score, band FROM cs_health_snapshots
		WHERE org_id = ? AND snapshot_date >= ? ORDER BY snapshot_date`, orgID, since.Format("2006-01-02"))
	return rows, err
}

// GetScoresOn returns every account's latest score on or before a date, in one
// query (alerts and digests used to run one query per account).
func GetScoresOn(ctx context.Context, database db.Database, date time.Time) (map[int64]int, error) {
	var rows []struct {
		OrgID int64 `db:"org_id"`
		Score int   `db:"score"`
	}
	err := database.Select(&rows, `
		SELECT h.org_id, h.score FROM cs_health_snapshots h
		JOIN (SELECT org_id, MAX(snapshot_date) AS d FROM cs_health_snapshots WHERE snapshot_date <= ? GROUP BY org_id) latest
		  ON latest.org_id = h.org_id AND latest.d = h.snapshot_date`, date.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int, len(rows))
	for _, r := range rows {
		out[r.OrgID] = r.Score
	}
	return out, nil
}

// WeekCount is tickets created in a week.
type WeekCount struct {
	Week  string `db:"week"`
	Count int    `db:"n"`
}

// GetWeeklyTicketVolume returns tickets created per week (week starting Monday).
func GetWeeklyTicketVolume(ctx context.Context, database db.Database, orgID int64, since time.Time) ([]WeekCount, error) {
	var rows []WeekCount
	err := database.Select(&rows, `
		SELECT date(created_at, 'weekday 0', '-6 days') AS week, COUNT(*) AS n
		FROM cs_ticket_facts WHERE org_id = ? AND created_at >= ?
		GROUP BY week ORDER BY week`, orgID, sqlTime(since))
	return rows, err
}

// TryRecordCSAlert records an account alert and reports whether it is new.
func TryRecordCSAlert(ctx context.Context, database db.Database, orgID int64, kind, ref string) (bool, error) {
	res, err := database.ExecContext(ctx, `INSERT OR IGNORE INTO cs_alert_log (org_id, kind, ref) VALUES (?, ?, ?)`, orgID, kind, ref)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// PruneTicketFacts removes facts for tickets not updated since the cutoff.
func PruneTicketFacts(ctx context.Context, database db.Database, before time.Time) error {
	if _, err := database.ExecContext(ctx, `DELETE FROM cs_ticket_facts WHERE updated_at < ?`, sqlTime(before)); err != nil {
		return err
	}
	_, err := database.ExecContext(ctx, `DELETE FROM cs_sla_breaches WHERE breach_at < ?`, sqlTime(before))
	return err
}

// CountCSOrgs returns how many organizations have been synced.
func CountCSOrgs(ctx context.Context, database db.Database) int {
	var n int
	_ = database.QueryRowContext(ctx, `SELECT COUNT(*) FROM cs_orgs`).Scan(&n)
	return n
}
