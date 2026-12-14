package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/nukosuke/go-zendesk/zendesk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ticketWith(f func(*zendesk.Ticket)) zendesk.Ticket {
	t := zendesk.Ticket{ID: 1, Tags: []string{"vip"}, Priority: "urgent", Status: "open", OrganizationID: 77, GroupID: json.Number("5"),
		CustomFields: []zendesk.CustomField{{ID: 900, Value: "Enterprise"}, {ID: 901, Value: []interface{}{"a", "b"}}}}
	if f != nil {
		f(&t)
	}
	return t
}

func TestRuleConditionsMatch(t *testing.T) {
	tk := ticketWith(nil)
	assert.True(t, (&RuleConditions{}).Matches(&tk))
	assert.True(t, (&RuleConditions{OrgIDs: []int64{1, 77}, Priorities: []string{"High", "Urgent"}, GroupIDs: []int64{5}, Statuses: []string{"open"}}).Matches(&tk))
	assert.False(t, (&RuleConditions{OrgIDs: []int64{1}}).Matches(&tk))
	assert.False(t, (&RuleConditions{Priorities: []string{"low"}}).Matches(&tk))
	assert.False(t, (&RuleConditions{GroupIDs: []int64{6}}).Matches(&tk))
	assert.True(t, (&RuleConditions{CustomFields: []FieldCondition{{ID: 900, Value: "enterprise"}}}).Matches(&tk), "case-insensitive")
	assert.True(t, (&RuleConditions{CustomFields: []FieldCondition{{ID: 901, Value: "b"}}}).Matches(&tk), "multi-select")
	assert.False(t, (&RuleConditions{CustomFields: []FieldCondition{{ID: 902, Value: "x"}}}).Matches(&tk), "missing field")
}

func TestRuleConditionsRoundTripAndSummary(t *testing.T) {
	c := RuleConditions{OrgIDs: []int64{77}, OrgNames: []string{"Acme"}, Priorities: []string{"urgent"}, CustomFields: []FieldCondition{{ID: 900, Title: "Plan", Value: "Enterprise"}}}
	back := ParseRuleConditions(c.JSON())
	assert.Equal(t, &c, back)
	assert.Equal(t, "Org: Acme · Priority: urgent · Plan = Enterprise", back.Summary())
	assert.Equal(t, "", (&RuleConditions{}).JSON())
	assert.True(t, ParseRuleConditions("garbage").IsEmpty())
}

func TestMatchAlertsForTicketWithConditionsAndAnyTag(t *testing.T) {
	urgentAcme := (&RuleConditions{OrgIDs: []int64{77}, Priorities: []string{"urgent"}}).JSON()
	alerts := []models.TagAlert{
		{ID: 1, Tag: "vip", AlertType: AlertTypeNewTicket}, // tag only (legacy)
		{ID: 2, Tag: "vip", AlertType: AlertTypeNewTicket, Conditions: (&RuleConditions{Priorities: []string{"low"}}).JSON()},
		{ID: 3, Tag: AnyTag, AlertType: AlertTypeNewTicket, Conditions: urgentAcme}, // no tag, conditions
		{ID: 4, Tag: AnyTag, AlertType: AlertTypeNewTicket},                         // unsafe: never fires
		{ID: 5, Tag: "billing", AlertType: AlertTypeNewTicket},
	}
	tk := ticketWith(nil)
	got := matchAlertsForTicket(&tk, buildTagIndex(alerts))
	var ids []int
	for _, a := range got {
		ids = append(ids, a.ID)
	}
	assert.ElementsMatch(t, []int{1, 3}, ids)
}

func TestBuildBoard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/tokens":
			_, _ = io.WriteString(w, `{"access_token":"t","expires_in":1800}`)
		case "/api/v2/users/show_many.json":
			assert.Equal(t, "9", r.URL.Query().Get("ids"))
			_, _ = io.WriteString(w, `{"users":[{"id":9,"name":"Pat","email":"pat@example.com"}]}`)
		case "/api/v2/organizations/show_many.json":
			assert.True(t, strings.Contains(r.URL.Query().Get("ids"), "77"))
			_, _ = io.WriteString(w, `{"organizations":[{"id":77,"name":"Acme"}]}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	t.Setenv("ZENDESK_BASE_URL", srv.URL)
	resetOAuthTokenCache()
	zc, err := NewZendeskClientFromSettings(oauthSettings(), nil, &http.Client{})
	require.NoError(t, err)

	now := time.Now()
	tickets := []zendesk.Ticket{
		{ID: 1, Subject: "Later", OrganizationID: 77, AssigneeID: 9},
		{ID: 2, Subject: "Soon", OrganizationID: 77},
		{ID: 3, Subject: "No SLA"},
		{ID: 4, Subject: "Paused"},
	}
	sla := map[int64]SLAInfo{
		1: {PolicyMetrics: []SLAPolicyMetric{{Metric: "first_reply_time", Stage: "active", BreachAt: now.Add(3 * time.Hour)}, {Metric: "full_resolution_time", Stage: "active", BreachAt: now.Add(48 * time.Hour)}}},
		2: {PolicyMetrics: []SLAPolicyMetric{{Metric: "next_reply_time", Stage: "active", BreachAt: now.Add(-10 * time.Minute)}}},
		4: {PolicyMetrics: []SLAPolicyMetric{{Metric: "first_reply_time", Stage: "paused", BreachAt: now.Add(time.Hour)}}},
	}
	snap := BuildBoard(context.Background(), nil, zc, tickets, sla, now)
	require.Len(t, snap.Tickets, 2)
	assert.Equal(t, int64(2), snap.Tickets[0].ID, "most urgent first")
	assert.Equal(t, "Acme", snap.Tickets[0].OrgName)
	assert.Equal(t, "Pat", snap.Tickets[1].AssigneeName)
	assert.Equal(t, MetricTypeReply, snap.Tickets[1].Metric)
	assert.Equal(t, 1, snap.Tickets[1].OtherMetrics)

	Board.Set(snap)
	got := Board.Get()
	got.Tickets[0].Subject = "mutated"
	assert.Equal(t, "Soon", Board.Get().Tickets[0].Subject, "Get returns a copy")
}
