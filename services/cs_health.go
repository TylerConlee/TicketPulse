package services

import (
	"fmt"
	"math"
	"time"
)

// Health bands.
const (
	BandHealthy = "healthy"
	BandWatch   = "watch"
	BandAtRisk  = "at_risk"
)

// AccountActivity is everything the health model looks at for one organization.
// It is built from synced ticket metadata and TicketPulse's own SLA breach log.
type AccountActivity struct {
	OpenTickets       int
	UrgentOpen        int // open tickets with high or urgent priority
	EscalatedOpen     int // open tickets carrying an escalation tag
	SLABreaches30d    int
	GoodCSAT90d       int
	BadCSAT90d        int
	Tickets30d        int
	Tickets90dBefore  int // tickets in the 90 days before the last 30
	LastTicketAt      time.Time
	HasTicketHistory  bool
	RenewalDate       time.Time // zero if unknown
	RenewalWindowDays int
}

// HealthSignal explains one contribution to the score.
type HealthSignal struct {
	Key    string
	Label  string
	Detail string
	Points int // negative lowers the score
}

// HealthResult is a scored account.
type HealthResult struct {
	Score          int
	Band           string
	Signals        []HealthSignal
	DaysToRenewal  int // -1 when unknown
	InRenewal      bool
	RenewalAtRisk  bool
	DaysSinceLast  int // -1 when no tickets
	VolumeSpike    bool
	SilenceFlagged bool
}

// ScoreAccount computes a transparent 0-100 health score. It starts at 100 and
// applies capped deductions per signal so one noisy factor can't zero an account.
func ScoreAccount(a *AccountActivity, w *HealthWeights, silenceDays int, now time.Time) HealthResult {
	r := HealthResult{Score: 100, DaysToRenewal: -1, DaysSinceLast: -1}
	add := func(key, label, detail string, pts int) {
		if pts == 0 {
			return
		}
		r.Signals = append(r.Signals, HealthSignal{Key: key, Label: label, Detail: detail, Points: pts})
		r.Score += pts
	}
	capped := func(n, each, limit int) int {
		v := n * each
		if limit > 0 && v > limit {
			v = limit
		}
		return v
	}

	if a.UrgentOpen > 0 {
		add("urgent_open", "High-priority tickets open", fmt.Sprintf("%d open", a.UrgentOpen), -capped(a.UrgentOpen, w.UrgentOpen, w.UrgentOpenCap))
	}
	if a.EscalatedOpen > 0 {
		add("escalation", "Open escalations", fmt.Sprintf("%d open", a.EscalatedOpen), -capped(a.EscalatedOpen, w.Escalation, w.EscalationCap))
	}
	if a.SLABreaches30d > 0 {
		add("sla_breach", "SLA breaches", fmt.Sprintf("%d in the last 30 days", a.SLABreaches30d), -capped(a.SLABreaches30d, w.SLABreach, w.SLABreachCap))
	}
	if a.BadCSAT90d > 0 {
		add("bad_csat", "Negative CSAT", fmt.Sprintf("%d bad ratings in 90 days", a.BadCSAT90d), -capped(a.BadCSAT90d, w.BadCSAT, w.BadCSATCap))
	}
	if a.GoodCSAT90d > 0 {
		add("good_csat", "Positive CSAT", fmt.Sprintf("%d good ratings in 90 days", a.GoodCSAT90d), capped(a.GoodCSAT90d, w.GoodCSAT, w.GoodCSATCap))
	}
	if backlog := a.OpenTickets - a.UrgentOpen; backlog > 3 {
		add("backlog", "Large open backlog", fmt.Sprintf("%d open tickets", a.OpenTickets), -capped(backlog-3, w.BacklogPerTicket, w.BacklogCap))
	}

	// Volume spike: last 30 days vs. the monthly average of the 90 days before.
	baseline := float64(a.Tickets90dBefore) / 3.0
	if a.Tickets30d >= 5 && float64(a.Tickets30d) > 2*math.Max(baseline, 1) {
		r.VolumeSpike = true
		add("volume_spike", "Ticket volume spike", fmt.Sprintf("%d tickets in 30 days vs. ~%.0f/month before", a.Tickets30d, baseline), -w.VolumeSpike)
	}

	if !a.LastTicketAt.IsZero() {
		r.DaysSinceLast = int(now.Sub(a.LastTicketAt).Hours() / 24)
		if silenceDays > 0 && r.DaysSinceLast >= silenceDays && a.HasTicketHistory {
			r.SilenceFlagged = true
			add("silence", "Gone quiet", fmt.Sprintf("No tickets in %d days", r.DaysSinceLast), -w.Silence)
		}
	}

	if r.Score > 100 {
		r.Score = 100
	}
	if r.Score < 0 {
		r.Score = 0
	}
	switch {
	case r.Score >= 80:
		r.Band = BandHealthy
	case r.Score >= 60:
		r.Band = BandWatch
	default:
		r.Band = BandAtRisk
	}

	if !a.RenewalDate.IsZero() {
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		rd := time.Date(a.RenewalDate.Year(), a.RenewalDate.Month(), a.RenewalDate.Day(), 0, 0, 0, 0, time.UTC)
		r.DaysToRenewal = int(rd.Sub(today).Hours() / 24)
		window := a.RenewalWindowDays
		if window <= 0 {
			window = 90
		}
		r.InRenewal = r.DaysToRenewal >= 0 && r.DaysToRenewal <= window
		r.RenewalAtRisk = r.InRenewal && r.Band != BandHealthy
	}
	return r
}

// ParseRenewalDate accepts the date formats Zendesk date fields and common text
// fields use.
func ParseRenewalDate(v string) (time.Time, bool) {
	for _, layout := range []string{"2006-01-02", time.RFC3339, "2006-01-02T15:04:05Z", "01/02/2006", "1/2/2006", "2006/01/02", "Jan 2, 2006", "January 2, 2006"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
