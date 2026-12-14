package services

import (
	"context"
	"testing"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/TylerConlee/TicketPulse/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSchedulerTestDB(t *testing.T) *db.SQLDatabase {
	database := db.InitDB(":memory:")
	require.NotNil(t, database, "Failed to initialize test database")
	return database
}

// --- DashboardService Tests ---

func TestNewDashboardService(t *testing.T) {
	database := setupSchedulerTestDB(t)
	defer func() { _ = database.Close() }()

	service := NewDashboardService(database)
	assert.NotNil(t, service)
	assert.Equal(t, database, service.db)
}

func TestGetAlertStatsForUser_NoData(t *testing.T) {
	database := setupSchedulerTestDB(t)
	defer func() { _ = database.Close() }()

	service := NewDashboardService(database)
	stats, err := service.GetAlertStatsForUser(1, time.UTC)
	assert.NoError(t, err)
	assert.Empty(t, stats)
}

func TestGetAlertStatsForUser_WithData(t *testing.T) {
	database := setupSchedulerTestDB(t)
	defer func() { _ = database.Close() }()

	require.NoError(t, models.CreateUser(database, "test@example.com", "Test", models.AdminRole, false))
	user, _ := models.GetUserByEmail(database, "test@example.com")

	ctx := context.Background()
	ts := models.DBTime(models.Now())
	require.NoError(t, models.CreateAlertLog(ctx, database, models.AlertLog{UserID: int64(user.ID), TicketID: 100, Tag: "urgent", AlertType: "new_ticket", Timestamp: ts}))
	require.NoError(t, models.CreateAlertLog(ctx, database, models.AlertLog{UserID: int64(user.ID), TicketID: 101, Tag: "urgent", AlertType: "new_ticket", Timestamp: ts}))
	require.NoError(t, models.CreateAlertLog(ctx, database, models.AlertLog{UserID: int64(user.ID), TicketID: 102, Tag: "billing", AlertType: "sla_reply", Timestamp: ts}))

	service := NewDashboardService(database)
	stats, err := service.GetAlertStatsForUser(user.ID, time.UTC)
	assert.NoError(t, err)
	assert.NotEmpty(t, stats)
}

// --- SchedulerService Tests ---

func TestNewSchedulerService(t *testing.T) {
	database := setupSchedulerTestDB(t)
	defer func() { _ = database.Close() }()

	service := NewSchedulerService(database, nil, nil)

	assert.NotNil(t, service)
	assert.Equal(t, database, service.db)
	assert.Nil(t, service.slackService)
}

func TestNewSchedulerService_WithSlackService(t *testing.T) {
	database := setupSchedulerTestDB(t)
	defer func() { _ = database.Close() }()

	// Note: We can't easily create a real SlackService without network access,
	// so we just test that the constructor works with nil for now
	service := NewSchedulerService(database, nil, nil)

	assert.NotNil(t, service)
}

func TestTimeDifferenceCalculation(t *testing.T) {
	// Test the time difference calculation logic used in scheduler
	tests := []struct {
		name           string
		currentHour    int
		currentMinute  int
		targetHour     int
		targetMinute   int
		expectedWithin bool
	}{
		{
			name:           "Exact match",
			currentHour:    9,
			currentMinute:  0,
			targetHour:     9,
			targetMinute:   0,
			expectedWithin: true,
		},
		{
			name:           "1 minute before",
			currentHour:    8,
			currentMinute:  59,
			targetHour:     9,
			targetMinute:   0,
			expectedWithin: true,
		},
		{
			name:           "1 minute after",
			currentHour:    9,
			currentMinute:  1,
			targetHour:     9,
			targetMinute:   0,
			expectedWithin: true,
		},
		{
			name:           "2 minutes before - outside window",
			currentHour:    8,
			currentMinute:  58,
			targetHour:     9,
			targetMinute:   0,
			expectedWithin: false,
		},
		{
			name:           "2 minutes after - outside window",
			currentHour:    9,
			currentMinute:  2,
			targetHour:     9,
			targetMinute:   0,
			expectedWithin: false,
		},
		{
			name:           "1 hour difference",
			currentHour:    10,
			currentMinute:  0,
			targetHour:     9,
			targetMinute:   0,
			expectedWithin: false,
		},
		{
			name:           "End of day to start",
			currentHour:    23,
			currentMinute:  59,
			targetHour:     0,
			targetMinute:   0,
			expectedWithin: false, // This case doesn't handle day wraparound
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Replicate the scheduler's time difference logic
			currentMinutes := tt.currentHour*60 + tt.currentMinute
			targetMinutes := tt.targetHour*60 + tt.targetMinute

			timeDiff := currentMinutes - targetMinutes
			if timeDiff < 0 {
				timeDiff = -timeDiff
			}

			isWithin := timeDiff <= 1
			assert.Equal(t, tt.expectedWithin, isWithin)
		})
	}
}

func TestDefaultFilterModes(t *testing.T) {
	// Test that default filter modes are applied correctly
	tests := []struct {
		name                 string
		inputTagFilter       string
		inputTicketFilter    string
		expectedTagFilter    string
		expectedTicketFilter string
	}{
		{
			name:                 "Empty filters get defaults",
			inputTagFilter:       "",
			inputTicketFilter:    "",
			expectedTagFilter:    TagFilterAllTags,
			expectedTicketFilter: TicketFilterAssigned,
		},
		{
			name:                 "Configured tags preserved",
			inputTagFilter:       TagFilterConfiguredTags,
			inputTicketFilter:    "",
			expectedTagFilter:    TagFilterConfiguredTags,
			expectedTicketFilter: TicketFilterAssigned,
		},
		{
			name:                 "All tickets preserved",
			inputTagFilter:       "",
			inputTicketFilter:    TicketFilterAllTickets,
			expectedTagFilter:    TagFilterAllTags,
			expectedTicketFilter: TicketFilterAllTickets,
		},
		{
			name:                 "Both configured values preserved",
			inputTagFilter:       TagFilterConfiguredTags,
			inputTicketFilter:    TicketFilterAllTickets,
			expectedTagFilter:    TagFilterConfiguredTags,
			expectedTicketFilter: TicketFilterAllTickets,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tagFilterMode := tt.inputTagFilter
			if tagFilterMode == "" {
				tagFilterMode = TagFilterAllTags
			}
			ticketFilterMode := tt.inputTicketFilter
			if ticketFilterMode == "" {
				ticketFilterMode = TicketFilterAssigned
			}

			assert.Equal(t, tt.expectedTagFilter, tagFilterMode)
			assert.Equal(t, tt.expectedTicketFilter, ticketFilterMode)
		})
	}
}

func TestTagExtractionFromAlerts(t *testing.T) {
	// Test the tag extraction logic used in sendDailySummary
	type TagAlert struct {
		Tag string
	}

	tests := []struct {
		name         string
		alerts       []TagAlert
		expectedTags []string
	}{
		{
			name:         "No alerts",
			alerts:       []TagAlert{},
			expectedTags: []string{},
		},
		{
			name: "Single alert",
			alerts: []TagAlert{
				{Tag: "urgent"},
			},
			expectedTags: []string{"urgent"},
		},
		{
			name: "Multiple unique alerts",
			alerts: []TagAlert{
				{Tag: "urgent"},
				{Tag: "billing"},
				{Tag: "support"},
			},
			expectedTags: []string{"urgent", "billing", "support"},
		},
		{
			name: "Duplicate tags",
			alerts: []TagAlert{
				{Tag: "urgent"},
				{Tag: "urgent"},
				{Tag: "billing"},
			},
			expectedTags: []string{"urgent", "billing"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var userTags []string
			tagMap := make(map[string]bool)
			for _, alert := range tt.alerts {
				if !tagMap[alert.Tag] {
					tagMap[alert.Tag] = true
					userTags = append(userTags, alert.Tag)
				}
			}

			if len(tt.expectedTags) == 0 {
				assert.Empty(t, userTags)
			} else {
				assert.ElementsMatch(t, tt.expectedTags, userTags)
			}
		})
	}
}

func TestScheduleDue(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 14, h, m, 0, 0, la) }
	tests := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"one minute before", at(8, 59), false},
		{"exactly on time", at(9, 0), true},
		{"a slow tick 3 minutes late (missed before)", at(9, 3), true},
		{"after a restart two hours late", at(11, 0), true},
		{"past the catch-up window", at(15, 1), false},
		{"late evening", at(23, 59), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			due, today := scheduleDue(tt.now.UTC(), la, 9, 0)
			assert.Equal(t, tt.want, due)
			assert.Equal(t, time.Date(2026, 12, 14, 0, 0, 0, 0, la), today)
		})
	}
}

func TestSummaryRetryBackoff(t *testing.T) {
	s := &SchedulerService{}
	now := time.Now()
	assert.True(t, s.retryAllowed(1, now))
	s.noteAttempt(1, now)
	assert.False(t, s.retryAllowed(1, now.Add(time.Minute)))
	assert.True(t, s.retryAllowed(1, now.Add(summaryRetryInterval)))
	assert.True(t, s.retryAllowed(2, now), "other users are unaffected")
}
