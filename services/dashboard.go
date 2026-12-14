package services

import (
	"sort"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/TylerConlee/TicketPulse/models"
)

type DashboardService struct {
	db db.Database
}

func NewDashboardService(db db.Database) *DashboardService {
	return &DashboardService{db: db}
}

type AlertStats struct {
	Date       string `db:"date"`
	AlertType  string `db:"alert_type"`
	Tag        string `db:"tag"`
	AlertCount int    `db:"alert_count"`
}

// GetAlertStatsForUser returns daily alert counts by type and tag for the last
// 14 days, with days counted in loc. Stored timestamps are UTC, so rows are
// bucketed here rather than with SQLite's DATE(), which only knows UTC.
func (ds *DashboardService) GetAlertStatsForUser(userID int, loc *time.Location) ([]AlertStats, error) {
	if loc == nil {
		loc = time.UTC
	}
	nowLocal := models.Now().In(loc)
	firstDay := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -14)

	var rows []struct {
		Timestamp string `db:"timestamp"`
		AlertType string `db:"alert_type"`
		Tag       string `db:"tag"`
	}
	if err := ds.db.Select(&rows,
		`SELECT timestamp, alert_type, tag FROM alert_logs WHERE user_id = ? AND timestamp >= ?`,
		userID, models.DBTime(firstDay)); err != nil {
		return nil, err
	}

	type key struct{ date, alertType, tag string }
	counts := map[key]int{}
	for i := range rows {
		t, err := models.ParseDBTime(rows[i].Timestamp)
		if err != nil {
			continue
		}
		counts[key{t.In(loc).Format("2006-01-02"), rows[i].AlertType, rows[i].Tag}]++
	}
	stats := make([]AlertStats, 0, len(counts))
	for k, n := range counts {
		stats = append(stats, AlertStats{Date: k.date, AlertType: k.alertType, Tag: k.tag, AlertCount: n})
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].Date != stats[j].Date {
			return stats[i].Date < stats[j].Date
		}
		if stats[i].AlertType != stats[j].AlertType {
			return stats[i].AlertType < stats[j].AlertType
		}
		return stats[i].Tag < stats[j].Tag
	})
	return stats, nil
}
