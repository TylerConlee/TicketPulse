package services

import (
	"strings"
	"testing"
	"time"

	"github.com/nukosuke/go-zendesk/zendesk"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPreviousWorkDayEnd(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	opts := SummaryOptions{
		Timezone:     "America/Los_Angeles",
		WorkDayStart: time.Date(2000, 1, 1, 9, 0, 0, 0, time.UTC),
		WorkDayEnd:   time.Date(2000, 1, 1, 17, 0, 0, 0, time.UTC),
	}
	at := func(y int, m time.Month, d, h, min int) time.Time { return time.Date(y, m, d, h, min, 0, 0, la) }

	tests := []struct {
		name     string
		now      time.Time
		workDays string
		want     time.Time
	}{
		// Dec 14 2026 is a Monday.
		{"Tuesday morning -> Monday 17:00", at(2026, 12, 15, 8, 0), "", at(2026, 12, 14, 17, 0)},
		{"Tuesday mid-day -> Monday 17:00 (was: start of today)", at(2026, 12, 15, 11, 0), "", at(2026, 12, 14, 17, 0)},
		{"Tuesday evening -> Tuesday 17:00", at(2026, 12, 15, 18, 0), "", at(2026, 12, 15, 17, 0)},
		{"Monday morning skips the weekend -> Friday 17:00", at(2026, 12, 14, 8, 0), "", at(2026, 12, 11, 17, 0)},
		{"custom work days: Sunday morning -> Thursday", at(2026, 12, 13, 8, 0), `["Monday","Tuesday","Wednesday","Thursday"]`, at(2026, 12, 10, 17, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := opts
			o.WorkDays = tt.workDays
			got, err := previousWorkDayEnd(tt.now, &o)
			require.NoError(t, err)
			assert.True(t, got.Equal(tt.want), "got %s, want %s", got, tt.want)
		})
	}

	_, err = previousWorkDayEnd(time.Now(), &SummaryOptions{Timezone: "Invalid/Timezone"})
	assert.Error(t, err)
}

func TestFilterTicketsByTags(t *testing.T) {
	tickets := []zendesk.Ticket{
		{ID: 1, Tags: []string{"billing", "urgent", "support"}},
		{ID: 2, Tags: []string{"sales", "priority"}},
		{ID: 3, Tags: []string{"billing"}},
		{ID: 4, Tags: []string{"support", "technical"}},
		{ID: 5, Tags: []string{}},
	}

	tests := []struct {
		name        string
		userTags    []string
		expectedIDs []int64
	}{
		{
			name:        "Single tag filter",
			userTags:    []string{"billing"},
			expectedIDs: []int64{1, 3},
		},
		{
			name:        "Multiple tags filter",
			userTags:    []string{"billing", "sales"},
			expectedIDs: []int64{1, 2, 3},
		},
		{
			name:        "No matching tags",
			userTags:    []string{"nonexistent"},
			expectedIDs: []int64{},
		},
		{
			name:        "Empty user tags",
			userTags:    []string{},
			expectedIDs: []int64{},
		},
		{
			name:        "All tickets match with support tag",
			userTags:    []string{"support"},
			expectedIDs: []int64{1, 4},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := filterTicketsByTags(tickets, tt.userTags)

			var resultIDs []int64
			for _, ticket := range result {
				resultIDs = append(resultIDs, ticket.ID)
			}

			if len(tt.expectedIDs) == 0 {
				assert.Empty(t, resultIDs)
			} else {
				assert.ElementsMatch(t, tt.expectedIDs, resultIDs)
			}
		})
	}
}

func TestFilterTicketsWithActiveSLA(t *testing.T) {
	now := time.Now()

	tickets := []zendesk.Ticket{
		{ID: 1},
		{ID: 2},
		{ID: 3},
		{ID: 4},
	}

	slaData := map[int64]SLAInfo{
		1: {
			PolicyMetrics: []SLAPolicyMetric{
				{BreachAt: now.Add(1 * time.Hour), Stage: "active", Metric: "reply_time"},
			},
		},
		2: {
			PolicyMetrics: []SLAPolicyMetric{
				{BreachAt: now.Add(-1 * time.Hour), Stage: "completed", Metric: "reply_time"},
			},
		},
		3: {
			PolicyMetrics: []SLAPolicyMetric{
				{BreachAt: now.Add(2 * time.Hour), Stage: "active", Metric: "resolution_time"},
				{BreachAt: now.Add(-30 * time.Minute), Stage: "completed", Metric: "reply_time"},
			},
		},
		// Ticket 4 has no SLA data
	}

	tests := []struct {
		name        string
		tickets     []zendesk.Ticket
		slaData     map[int64]SLAInfo
		expectedIDs []int64
	}{
		{
			name:        "Filter tickets with active SLA",
			tickets:     tickets,
			slaData:     slaData,
			expectedIDs: []int64{1, 3},
		},
		{
			name:        "Empty SLA data",
			tickets:     tickets,
			slaData:     map[int64]SLAInfo{},
			expectedIDs: []int64{},
		},
		{
			name:        "Empty tickets",
			tickets:     []zendesk.Ticket{},
			slaData:     slaData,
			expectedIDs: []int64{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := filterTicketsWithActiveSLA(tt.tickets, tt.slaData)

			var resultIDs []int64
			for _, ticket := range result {
				resultIDs = append(resultIDs, ticket.ID)
			}

			if len(tt.expectedIDs) == 0 {
				assert.Empty(t, resultIDs)
			} else {
				assert.ElementsMatch(t, tt.expectedIDs, resultIDs)
			}
		})
	}
}

func TestTruncateDescription(t *testing.T) {
	tests := []struct {
		name      string
		desc      string
		wordCount int
		expected  string
	}{
		{"short description stays", "Hello world", 5, "Hello world"},
		{"exact word count", "one two three", 3, "one two three"},
		{"truncates with ellipsis", "one two three four five six", 3, "one two three..."},
		{"empty string", "", 5, ""},
		{"single word within limit", "hello", 5, "hello"},
		{"single word at limit", "hello", 1, "hello"},
		{"two words truncated to one", "hello world", 1, "hello..."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := truncateDescription(tt.desc, tt.wordCount)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestSummaryFilterConstants(t *testing.T) {
	// Verify filter constants are defined correctly
	assert.Equal(t, "all_tags", TagFilterAllTags)
	assert.Equal(t, "configured_tags", TagFilterConfiguredTags)
	assert.Equal(t, "all_tickets", TicketFilterAllTickets)
	assert.Equal(t, "assigned_tickets", TicketFilterAssigned)
}

func TestCompileSummaryMessage(t *testing.T) {
	now := time.Now()
	sum := &DailySummary{
		AgentName:     "Test User",
		Since:         now.Add(-24 * time.Hour),
		Updated:       []zendesk.Ticket{{ID: 1, Subject: "Test Ticket"}, {ID: 2, Subject: "SLA Ticket"}},
		AwaitingReply: []zendesk.Ticket{{ID: 1, Subject: "Test Ticket"}},
		WithActiveSLA: []zendesk.Ticket{{ID: 2, Subject: "SLA Ticket"}},
		SLAData: map[int64]SLAInfo{2: {PolicyMetrics: []SLAPolicyMetric{
			{Metric: "first_reply_time", Stage: "active", BreachAt: now.Add(90 * time.Minute)},
		}}},
		CSAT: []SatisfactionRating{{Score: "good", TicketID: 9, Comment: "Thanks!"}},
	}
	out := compileSummaryMessage(sum)
	for _, want := range []string{"Test User", "2 tickets were updated", "1 tickets are waiting on your reply", "#1 Test Ticket",
		"first_reply_time: breaches in 1h 30m", "good on #9: Thanks!"} {
		assert.Contains(t, out, want)
	}

	empty := compileSummaryMessage(&DailySummary{AgentName: "Empty User", Since: now})
	assert.Contains(t, empty, "No tickets are waiting on your reply")
	assert.Contains(t, empty, "No new satisfaction ratings")
}

// Slack rejects messages with more than 50 blocks; a busy agent's summary
// must stay well under that however many tickets it covers.
func TestSummaryBlocks_StayUnderSlackLimits(t *testing.T) {
	now := time.Now()
	sum := &DailySummary{AgentName: "Busy", Since: now.Add(-24 * time.Hour), Subdomain: "acme", SLAData: map[int64]SLAInfo{}}
	for i := 0; i < 300; i++ {
		tk := zendesk.Ticket{ID: int64(i + 1), Subject: strings.Repeat("Long <subject> & more ", 10)}
		sum.Updated = append(sum.Updated, tk)
		sum.AwaitingReply = append(sum.AwaitingReply, tk)
		sum.WithActiveSLA = append(sum.WithActiveSLA, tk)
		sum.SLAData[tk.ID] = SLAInfo{PolicyMetrics: []SLAPolicyMetric{{Metric: "next_reply_time", Stage: "active", BreachAt: now.Add(time.Hour)}}}
		sum.CSAT = append(sum.CSAT, SatisfactionRating{Score: "bad", TicketID: tk.ID, Comment: strings.Repeat("slow ", 100)})
	}
	blocks := summaryBlocks(sum, now)
	assert.LessOrEqual(t, len(blocks), 10)
	for _, b := range blocks {
		if sec, ok := b.(*slack.SectionBlock); ok {
			assert.LessOrEqual(t, len(sec.Text.Text), 3000)
			assert.NotContains(t, sec.Text.Text, "<subject>", "subjects must be escaped")
		}
	}
}
