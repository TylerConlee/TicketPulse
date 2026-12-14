package services

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/TylerConlee/TicketPulse/models"
	"github.com/nukosuke/go-zendesk/zendesk"
)

// BoardTicket is one open ticket with an active SLA target on the live board.
type BoardTicket struct {
	ID            int64     `json:"id"`
	Subject       string    `json:"subject"`
	Status        string    `json:"status"`
	Priority      string    `json:"priority"`
	OrgID         int64     `json:"org_id"`
	OrgName       string    `json:"org_name"`
	AssigneeID    int64     `json:"assignee_id"`
	AssigneeName  string    `json:"assignee_name"`
	AssigneeEmail string    `json:"-"`
	Mine          bool      `json:"mine"`
	GroupID       int64     `json:"group_id"`
	Metric        string    `json:"metric"`      // reply_time / resolution_time
	MetricName    string    `json:"metric_name"` // e.g. first_reply_time
	BreachAt      time.Time `json:"breach_at"`
	OtherMetrics  int       `json:"other_metrics"`
	Watched       bool      `json:"watched"`
}

// BoardSnapshot is the board as of the latest poll.
type BoardSnapshot struct {
	UpdatedAt time.Time     `json:"updated_at"`
	Tickets   []BoardTicket `json:"tickets"`
}

// BoardStore holds the latest board snapshot in memory. Ticket subjects are only
// kept here (never written to the database) and are replaced every poll.
type BoardStore struct {
	mu   sync.RWMutex
	snap BoardSnapshot
}

// Board is the process-wide live SLA board.
var Board = &BoardStore{}

// Set replaces the snapshot.
func (b *BoardStore) Set(s BoardSnapshot) {
	b.mu.Lock()
	b.snap = s
	b.mu.Unlock()
}

// Get returns a copy of the snapshot.
func (b *BoardStore) Get() BoardSnapshot {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := b.snap
	out.Tickets = append([]BoardTicket(nil), b.snap.Tickets...)
	return out
}

// BuildBoard selects each ticket's most urgent active SLA metric and enriches it
// with organization and assignee names.
func BuildBoard(ctx context.Context, database db.Database, zc *ZendeskClient, tickets []zendesk.Ticket, slaData map[int64]SLAInfo, now time.Time) BoardSnapshot {
	snap := BoardSnapshot{UpdatedAt: now}
	var orgIDs, assigneeIDs []int64
	seenOrg, seenAssignee := map[int64]bool{}, map[int64]bool{}

	for idx := range tickets {
		t := &tickets[idx]
		info, ok := slaData[t.ID]
		if !ok {
			continue
		}
		var best *SLAPolicyMetric
		active := 0
		for i := range info.PolicyMetrics {
			m := &info.PolicyMetrics[i]
			if m.Stage != "active" || m.BreachAt.IsZero() {
				continue
			}
			active++
			if best == nil || m.BreachAt.Before(best.BreachAt) {
				best = m
			}
		}
		if best == nil {
			continue
		}
		_, _, metricType, _ := slaMetricType(best.Metric)
		gid, _ := strconv.ParseInt(t.GroupID.String(), 10, 64)
		bt := BoardTicket{
			ID: t.ID, Subject: t.Subject, Status: t.Status, Priority: t.Priority,
			OrgID: t.OrganizationID, AssigneeID: t.AssigneeID, GroupID: gid,
			Metric: metricType, MetricName: best.Metric, BreachAt: best.BreachAt, OtherMetrics: active - 1,
		}
		snap.Tickets = append(snap.Tickets, bt)
		if t.OrganizationID != 0 && !seenOrg[t.OrganizationID] {
			seenOrg[t.OrganizationID] = true
			orgIDs = append(orgIDs, t.OrganizationID)
		}
		if t.AssigneeID != 0 && !seenAssignee[t.AssigneeID] {
			seenAssignee[t.AssigneeID] = true
			assigneeIDs = append(assigneeIDs, t.AssigneeID)
		}
	}

	orgNames := map[int64]string{}
	watched := map[int64]bool{}
	if database != nil {
		if rows, err := models.ListCSAccounts(ctx, database); err == nil {
			for i := range rows {
				r := &rows[i]
				orgNames[r.OrgID] = r.Name
				watched[r.OrgID] = r.Watched
			}
		}
	}
	if zc != nil {
		var missing []int64
		for _, id := range orgIDs {
			if _, ok := orgNames[id]; !ok {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			for id, o := range zc.ShowManyOrganizations(ctx, missing) {
				if o != nil {
					orgNames[id] = o.Name
				}
			}
		}
	}
	var assignees map[int64]*User
	if zc != nil && len(assigneeIDs) > 0 {
		assignees = zc.ShowManyUsers(ctx, assigneeIDs)
	}

	for i := range snap.Tickets {
		t := &snap.Tickets[i]
		t.OrgName = orgNames[t.OrgID]
		t.Watched = watched[t.OrgID]
		if u := assignees[t.AssigneeID]; u != nil {
			t.AssigneeName = u.Name
			t.AssigneeEmail = u.Email
		}
	}
	sort.Slice(snap.Tickets, func(i, j int) bool { return snap.Tickets[i].BreachAt.Before(snap.Tickets[j].BreachAt) })
	return snap
}

// slaMetricType maps Zendesk metric names to reply/resolution.
func slaMetricType(name string) (string, string, string, bool) {
	switch name {
	case "reply_time", "first_reply_time", "next_reply_time":
		return "", "", MetricTypeReply, true
	case "resolution_time", "full_resolution_time", "total_resolution_time", "periodic_update_time", "pausable_update_time":
		return "", "", MetricTypeResolution, true
	}
	return "", "", name, false
}
