package models

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Tag Cache Tests ---

func TestClearAndReplaceCachedTags_Empty(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := ClearAndReplaceCachedTags(database, []string{})
	assert.NoError(t, err)

	tags, err := GetCachedTags(database)
	assert.NoError(t, err)
	assert.Empty(t, tags)
}

func TestClearAndReplaceCachedTags_SingleTag(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := ClearAndReplaceCachedTags(database, []string{"billing"})
	assert.NoError(t, err)

	tags, err := GetCachedTags(database)
	assert.NoError(t, err)
	assert.Equal(t, []string{"billing"}, tags)
}

func TestClearAndReplaceCachedTags_MultipleTags(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := ClearAndReplaceCachedTags(database, []string{"urgent", "billing", "support"})
	assert.NoError(t, err)

	tags, err := GetCachedTags(database)
	assert.NoError(t, err)
	assert.Len(t, tags, 3)
	assert.Equal(t, []string{"billing", "support", "urgent"}, tags)
}

func TestClearAndReplaceCachedTags_ReplacesExisting(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := ClearAndReplaceCachedTags(database, []string{"old_tag1", "old_tag2"})
	require.NoError(t, err)

	tags, err := GetCachedTags(database)
	require.NoError(t, err)
	assert.Len(t, tags, 2)

	err = ClearAndReplaceCachedTags(database, []string{"new_tag1", "new_tag2", "new_tag3"})
	require.NoError(t, err)

	tags, err = GetCachedTags(database)
	assert.NoError(t, err)
	assert.Len(t, tags, 3)
	assert.Equal(t, []string{"new_tag1", "new_tag2", "new_tag3"}, tags)
}

func TestClearAndReplaceCachedTags_ClearsWhenEmptyAfterData(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := ClearAndReplaceCachedTags(database, []string{"tag1", "tag2"})
	require.NoError(t, err)

	err = ClearAndReplaceCachedTags(database, []string{})
	assert.NoError(t, err)

	tags, err := GetCachedTags(database)
	assert.NoError(t, err)
	assert.Empty(t, tags)
}

func TestGetCachedTags_Empty(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	tags, err := GetCachedTags(database)
	assert.NoError(t, err)
	assert.Empty(t, tags)
}

func TestGetCachedTags_OrderedAlphabetically(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := ClearAndReplaceCachedTags(database, []string{"zebra", "alpha", "mike", "bravo"})
	require.NoError(t, err)

	tags, err := GetCachedTags(database)
	assert.NoError(t, err)
	assert.Equal(t, []string{"alpha", "bravo", "mike", "zebra"}, tags)
}

// --- UpdateTagAlert Tests ---

func TestUpdateTagAlert(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	err = CreateTagAlert(database, user.ID, "urgent", "C111", "general", "new_ticket")
	require.NoError(t, err)

	alerts, err := GetTagAlertsByUser(database, user.ID)
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	alertID := alerts[0].ID

	err = UpdateTagAlert(database, alertID, "billing", "C222", "billing-team", "sla_reply")
	assert.NoError(t, err)

	updated, err := GetTagAlertByID(database, alertID)
	assert.NoError(t, err)
	assert.Equal(t, "billing", updated.Tag)
	assert.Equal(t, "C222", updated.SlackChannelID)
	assert.Equal(t, "billing-team", updated.SlackChannelName)
	assert.Equal(t, "sla_reply", updated.AlertType)
}

func TestUpdateTagAlert_NonExistent(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := UpdateTagAlert(database, 99999, "tag", "chan", "name", "type")
	assert.NoError(t, err)
}

// --- DeleteTagAlertsByIDs Tests ---

func TestDeleteTagAlertsByIDs_DeleteMultiple(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	err = CreateTagAlert(database, user.ID, "tag1", "C111", "general", "new_ticket")
	require.NoError(t, err)
	err = CreateTagAlert(database, user.ID, "tag2", "C111", "general", "sla_reply")
	require.NoError(t, err)
	err = CreateTagAlert(database, user.ID, "tag3", "C222", "billing", "ticket_update")
	require.NoError(t, err)

	alerts, err := GetTagAlertsByUser(database, user.ID)
	require.NoError(t, err)
	require.Len(t, alerts, 3)

	err = DeleteTagAlertsByIDs(database, user.ID, []int{alerts[0].ID, alerts[1].ID})
	assert.NoError(t, err)

	remaining, err := GetTagAlertsByUser(database, user.ID)
	assert.NoError(t, err)
	assert.Len(t, remaining, 1)
	assert.Equal(t, "tag3", remaining[0].Tag)
}

func TestDeleteTagAlertsByIDs_ScopedToUser(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "user1@example.com", "User 1", AdminRole, false)
	require.NoError(t, err)
	err = CreateUser(database, "user2@example.com", "User 2", AgentRole, false)
	require.NoError(t, err)

	user1, err := GetUserByEmail(database, "user1@example.com")
	require.NoError(t, err)
	user2, err := GetUserByEmail(database, "user2@example.com")
	require.NoError(t, err)

	err = CreateTagAlert(database, user1.ID, "tag1", "C111", "general", "new_ticket")
	require.NoError(t, err)
	err = CreateTagAlert(database, user2.ID, "tag2", "C222", "billing", "new_ticket")
	require.NoError(t, err)

	user2Alerts, err := GetTagAlertsByUser(database, user2.ID)
	require.NoError(t, err)
	require.Len(t, user2Alerts, 1)

	// User1 tries to delete User2's alert — should not work
	err = DeleteTagAlertsByIDs(database, user1.ID, []int{user2Alerts[0].ID})
	assert.NoError(t, err)

	// User2's alert should still exist
	remaining, err := GetTagAlertsByUser(database, user2.ID)
	assert.NoError(t, err)
	assert.Len(t, remaining, 1)
}

func TestDeleteTagAlertsByIDs_EmptyList(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := DeleteTagAlertsByIDs(database, 1, []int{})
	assert.NoError(t, err)
}

// --- GetTagAlertCountByUser Tests ---

func TestGetTagAlertCountByUser_Zero(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	count, err := GetTagAlertCountByUser(database, user.ID)
	assert.NoError(t, err)
	assert.Equal(t, 0, count)
}

func TestGetTagAlertCountByUser_WithAlerts(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	err = CreateTagAlert(database, user.ID, "tag1", "C111", "general", "new_ticket")
	require.NoError(t, err)
	err = CreateTagAlert(database, user.ID, "tag2", "C222", "billing", "sla_reply")
	require.NoError(t, err)

	count, err := GetTagAlertCountByUser(database, user.ID)
	assert.NoError(t, err)
	assert.Equal(t, 2, count)
}

func TestGetTagAlertCountByUser_IsolatedPerUser(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "user1@example.com", "User 1", AdminRole, false)
	require.NoError(t, err)
	err = CreateUser(database, "user2@example.com", "User 2", AgentRole, false)
	require.NoError(t, err)

	user1, err := GetUserByEmail(database, "user1@example.com")
	require.NoError(t, err)
	user2, err := GetUserByEmail(database, "user2@example.com")
	require.NoError(t, err)

	err = CreateTagAlert(database, user1.ID, "tag1", "C111", "general", "new_ticket")
	require.NoError(t, err)
	err = CreateTagAlert(database, user1.ID, "tag2", "C222", "billing", "sla_reply")
	require.NoError(t, err)
	err = CreateTagAlert(database, user2.ID, "tag3", "C333", "support", "ticket_update")
	require.NoError(t, err)

	count1, err := GetTagAlertCountByUser(database, user1.ID)
	assert.NoError(t, err)
	assert.Equal(t, 2, count1)

	count2, err := GetTagAlertCountByUser(database, user2.ID)
	assert.NoError(t, err)
	assert.Equal(t, 1, count2)
}

// --- Alert History Tests ---

func TestGetAlertHistoryStats_Empty(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	stats, err := GetAlertHistoryStats(database, user.ID, time.UTC)
	assert.NoError(t, err)
	assert.Equal(t, 0, stats.TotalAlerts)
	assert.Equal(t, 0, stats.AlertsToday)
	assert.Empty(t, stats.TopTags)
	assert.Empty(t, stats.TopTypes)
}

func TestGetAlertHistoryStats_WithData(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	today := Now().Format("2006-01-02") + " 10:00:00"
	yesterday := Now().Add(-24*time.Hour).Format("2006-01-02") + " 10:00:00"

	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 100, Tag: "urgent", AlertType: "new_ticket", Timestamp: today})
	require.NoError(t, err)
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 101, Tag: "urgent", AlertType: "sla_reply", Timestamp: today})
	require.NoError(t, err)
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 102, Tag: "billing", AlertType: "new_ticket", Timestamp: yesterday})
	require.NoError(t, err)

	stats, err := GetAlertHistoryStats(database, user.ID, time.UTC)
	assert.NoError(t, err)
	assert.Equal(t, 3, stats.TotalAlerts)
	assert.Equal(t, 2, stats.AlertsToday)
	assert.NotEmpty(t, stats.TopTags)
	assert.Equal(t, "urgent", stats.TopTags[0].Tag)
	assert.Equal(t, 2, stats.TopTags[0].Count)
	assert.NotEmpty(t, stats.TopTypes)
	assert.Equal(t, "new_ticket", stats.TopTypes[0].AlertType)
	assert.Equal(t, 2, stats.TopTypes[0].Count)
}

func TestGetAlertHistoryStats_IsolatedPerUser(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "user1@example.com", "User 1", AdminRole, false)
	require.NoError(t, err)
	err = CreateUser(database, "user2@example.com", "User 2", AgentRole, false)
	require.NoError(t, err)

	user1, err := GetUserByEmail(database, "user1@example.com")
	require.NoError(t, err)
	user2, err := GetUserByEmail(database, "user2@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	ts := Now().Format("2006-01-02") + " 12:00:00"

	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user1.ID), TicketID: 100, Tag: "urgent", AlertType: "new_ticket", Timestamp: ts})
	require.NoError(t, err)
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user2.ID), TicketID: 200, Tag: "billing", AlertType: "sla_reply", Timestamp: ts})
	require.NoError(t, err)

	stats1, _ := GetAlertHistoryStats(database, user1.ID, time.UTC)
	assert.Equal(t, 1, stats1.TotalAlerts)

	stats2, _ := GetAlertHistoryStats(database, user2.ID, time.UTC)
	assert.Equal(t, 1, stats2.TotalAlerts)
}

// --- GetAlertHistoryPaginated Tests ---

func TestGetAlertHistoryPaginated_Empty(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	logs, total, err := GetAlertHistoryPaginated(database, user.ID, 25, 0)
	assert.NoError(t, err)
	assert.Equal(t, 0, total)
	assert.Empty(t, logs)
}

func TestGetAlertHistoryPaginated_WithData(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	for i := 0; i < 5; i++ {
		ts := Now().Add(time.Duration(-i) * time.Hour).Format("2006-01-02 15:04:05")
		err = CreateAlertLog(ctx, database, AlertLog{
			UserID:    int64(user.ID),
			TicketID:  int64(100 + i),
			Tag:       "tag",
			AlertType: "new_ticket",
			Timestamp: ts,
		})
		require.NoError(t, err)
	}

	logs, total, err := GetAlertHistoryPaginated(database, user.ID, 25, 0)
	assert.NoError(t, err)
	assert.Equal(t, 5, total)
	assert.Len(t, logs, 5)
}

func TestGetAlertHistoryPaginated_Pagination(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	for i := 0; i < 10; i++ {
		ts := Now().Add(time.Duration(-i) * time.Hour).Format("2006-01-02 15:04:05")
		err = CreateAlertLog(ctx, database, AlertLog{
			UserID:    int64(user.ID),
			TicketID:  int64(100 + i),
			Tag:       "tag",
			AlertType: "new_ticket",
			Timestamp: ts,
		})
		require.NoError(t, err)
	}

	// First page
	page1, total, err := GetAlertHistoryPaginated(database, user.ID, 3, 0)
	assert.NoError(t, err)
	assert.Equal(t, 10, total)
	assert.Len(t, page1, 3)

	// Second page
	page2, total, err := GetAlertHistoryPaginated(database, user.ID, 3, 3)
	assert.NoError(t, err)
	assert.Equal(t, 10, total)
	assert.Len(t, page2, 3)

	// Pages should have different entries
	assert.NotEqual(t, page1[0].TicketID, page2[0].TicketID)

	// Beyond data
	pageBeyond, total, err := GetAlertHistoryPaginated(database, user.ID, 3, 100)
	assert.NoError(t, err)
	assert.Equal(t, 10, total)
	assert.Empty(t, pageBeyond)
}

// --- GetMostRecentAlertLogByTicketID Tests ---

func TestGetMostRecentAlertLogByTicketID_Found(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 500, Tag: "urgent", AlertType: "new_ticket", Timestamp: "2025-01-01 10:00:00"})
	require.NoError(t, err)
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 500, Tag: "urgent", AlertType: "sla_reply", Timestamp: "2025-01-02 10:00:00"})
	require.NoError(t, err)
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 500, Tag: "urgent", AlertType: "sla_resolution", Timestamp: "2025-01-03 10:00:00"})
	require.NoError(t, err)

	alertLog, err := GetMostRecentAlertLogByTicketID(database, 500)
	assert.NoError(t, err)
	require.NotNil(t, alertLog)
	assert.Equal(t, int64(500), alertLog.TicketID)
	assert.Equal(t, "sla_resolution", alertLog.AlertType)
	assert.Contains(t, alertLog.Timestamp, "2025-01-03")
}

func TestGetMostRecentAlertLogByTicketID_NotFound(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	alertLog, err := GetMostRecentAlertLogByTicketID(database, 99999)
	assert.Error(t, err)
	assert.Nil(t, alertLog)
}

func TestGetMostRecentAlertLogByTicketID_SingleEntry(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 600, Tag: "billing", AlertType: "ticket_update", Timestamp: "2025-06-15 14:30:00"})
	require.NoError(t, err)

	alertLog, err := GetMostRecentAlertLogByTicketID(database, 600)
	assert.NoError(t, err)
	require.NotNil(t, alertLog)
	assert.Equal(t, "ticket_update", alertLog.AlertType)
	assert.Equal(t, "billing", alertLog.Tag)
}

func TestGetMostRecentAlertLogByTicketID_DifferentTickets(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 100, Tag: "tag1", AlertType: "new_ticket", Timestamp: "2025-01-01 10:00:00"})
	require.NoError(t, err)
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 200, Tag: "tag2", AlertType: "sla_reply", Timestamp: "2025-01-02 10:00:00"})
	require.NoError(t, err)

	alertLog, err := GetMostRecentAlertLogByTicketID(database, 100)
	assert.NoError(t, err)
	require.NotNil(t, alertLog)
	assert.Equal(t, int64(100), alertLog.TicketID)
	assert.Equal(t, "new_ticket", alertLog.AlertType)
}

// --- CreateAlertLog Tests ---

func TestCreateAlertLog_Success(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	entry := AlertLog{
		UserID:    int64(user.ID),
		TicketID:  123,
		Tag:       "urgent",
		AlertType: "new_ticket",
		Timestamp: "2025-03-09 12:00:00",
	}
	err = CreateAlertLog(ctx, database, entry)
	assert.NoError(t, err)

	logs, total, err := GetAlertHistoryPaginated(database, user.ID, 10, 0)
	assert.NoError(t, err)
	assert.Equal(t, 1, total)
	require.Len(t, logs, 1)
	assert.Equal(t, int64(123), logs[0].TicketID)
	assert.Equal(t, "urgent", logs[0].Tag)
	assert.Equal(t, "new_ticket", logs[0].AlertType)
}

// --- SLA Alert Cache CRUD Tests ---

func TestSLAAlertCache_CreateAndGet(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	entry := SLAAlertCache{
		UserID:     int64(user.ID),
		TicketID:   100,
		AlertType:  "sla_reply",
		MetricType: "reply_time",
		BreachAt:   time.Now().Add(2 * time.Hour),
		Label:      "Less than 3 hours remaining",
	}
	err = CreateSLAAlertCache(ctx, database, &entry)
	assert.NoError(t, err)

	cached, err := GetSLAAlertCache(ctx, database, user.ID, 100, "sla_reply", "reply_time")
	assert.NoError(t, err)
	require.NotNil(t, cached)
	assert.Equal(t, "Less than 3 hours remaining", cached.Label)
	assert.Equal(t, int64(100), cached.TicketID)
}

func TestSLAAlertCache_GetNotFound(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	ctx := context.Background()
	cached, err := GetSLAAlertCache(ctx, database, 1, 999, "sla_reply", "reply_time")
	assert.Error(t, err)
	assert.Nil(t, cached)
}

func TestSLAAlertCache_ClearByID(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	entry := SLAAlertCache{
		UserID:     int64(user.ID),
		TicketID:   100,
		AlertType:  "sla_reply",
		MetricType: "reply_time",
		BreachAt:   time.Now().Add(2 * time.Hour),
		Label:      "test",
	}
	err = CreateSLAAlertCache(ctx, database, &entry)
	require.NoError(t, err)

	cached, err := GetSLAAlertCache(ctx, database, user.ID, 100, "sla_reply", "reply_time")
	require.NoError(t, err)
	require.NotNil(t, cached)

	err = ClearSLAAlertCache(ctx, database, cached.ID)
	assert.NoError(t, err)

	cached2, err := GetSLAAlertCache(ctx, database, user.ID, 100, "sla_reply", "reply_time")
	assert.Error(t, err)
	assert.Nil(t, cached2)
}

func TestSLAAlertCache_ClearByTicket(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	entries := []SLAAlertCache{
		{UserID: int64(user.ID), TicketID: 200, AlertType: "sla_reply", MetricType: "reply_time", BreachAt: time.Now().Add(2 * time.Hour), Label: "test reply"},
		{UserID: int64(user.ID), TicketID: 200, AlertType: "sla_resolution", MetricType: "resolution_time", BreachAt: time.Now().Add(4 * time.Hour), Label: "test resolution"},
	}
	for _, entry := range entries {
		err = CreateSLAAlertCache(ctx, database, &entry)
		require.NoError(t, err)
	}

	err = ClearSLAAlertCacheByTicket(ctx, database, 200)
	assert.NoError(t, err)

	cached, err := GetSLAAlertCache(ctx, database, user.ID, 200, "sla_reply", "reply_time")
	assert.Error(t, err)
	assert.Nil(t, cached)
}

// --- DailySummaryLog Tests ---

func TestDailySummaryLog_CreateAndGet(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	summaryDate := time.Date(2025, 3, 9, 0, 0, 0, 0, time.UTC)

	err = CreateDailySummaryLog(ctx, database, user.ID, summaryDate)
	assert.NoError(t, err)

	logEntry, err := GetDailySummaryLog(ctx, database, user.ID, summaryDate)
	assert.NoError(t, err)
	require.NotNil(t, logEntry)
	assert.Equal(t, int64(user.ID), logEntry.UserID)
}

func TestDailySummaryLog_GetNotFound(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	ctx := context.Background()
	logEntry, err := GetDailySummaryLog(ctx, database, 999, time.Now())
	assert.Error(t, err)
	assert.Nil(t, logEntry)
}

// --- ClearExpiredSLAAlertCache Tests ---

func TestClearExpiredSLAAlertCache_NoEntries(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	ctx := context.Background()
	err := ClearExpiredSLAAlertCache(ctx, database, 24*time.Hour)
	assert.NoError(t, err)
}

func TestClearExpiredSLAAlertCache_OnlyOldEntriesRemoved(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()

	recentEntry := SLAAlertCache{
		UserID:     int64(user.ID),
		TicketID:   100,
		AlertType:  "sla_reply",
		MetricType: "reply_time",
		BreachAt:   time.Now().Add(2 * time.Hour),
		Label:      "recent",
	}
	err = CreateSLAAlertCache(ctx, database, &recentEntry)
	require.NoError(t, err)

	err = ClearExpiredSLAAlertCache(ctx, database, 24*time.Hour)
	assert.NoError(t, err)

	cached, err := GetSLAAlertCache(ctx, database, user.ID, 100, "sla_reply", "reply_time")
	assert.NoError(t, err)
	assert.NotNil(t, cached)
}

// --- SkippedAlert Tests ---

func TestCreateSkippedAlert_Success(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	entry := SkippedAlert{
		TicketID:   100,
		UserID:     int64(user.ID),
		Tag:        "billing",
		AlertType:  "new_ticket",
		SkipReason: SkipReasonNewTicketOutsideWindow,
	}
	err = CreateSkippedAlert(ctx, database, &entry)
	assert.NoError(t, err)
}

func TestCreateSkippedAlert_WithMetricAndLabel(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	entry := SkippedAlert{
		TicketID:   200,
		UserID:     int64(user.ID),
		Tag:        "urgent",
		AlertType:  "sla_reply",
		SkipReason: SkipReasonSLADuplicate,
		MetricType: "reply_time",
		Label:      "Less than 1 hour remaining",
	}
	err = CreateSkippedAlert(ctx, database, &entry)
	assert.NoError(t, err)
}

// --- AcknowledgmentLog Tests ---

func TestCreateAcknowledgmentLog_Success(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	err = CreateAlertLog(ctx, database, AlertLog{
		UserID:    int64(user.ID),
		TicketID:  300,
		Tag:       "billing",
		AlertType: "new_ticket",
		Timestamp: "2025-06-15 10:00:00",
	})
	require.NoError(t, err)

	alertLog, err := GetMostRecentAlertLogByTicketID(database, 300)
	require.NoError(t, err)

	entry := AcknowledgmentLog{
		AlertLogID:    &alertLog.ID,
		TicketID:      300,
		SlackUserID:   "U12345",
		SlackUserName: "testuser",
	}
	err = CreateAcknowledgmentLog(ctx, database, entry)
	assert.NoError(t, err)
}

func TestCreateAcknowledgmentLog_NilAlertLogID(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	ctx := context.Background()
	entry := AcknowledgmentLog{
		AlertLogID:    nil,
		TicketID:      400,
		SlackUserID:   "U67890",
		SlackUserName: "anotheruser",
	}
	err := CreateAcknowledgmentLog(ctx, database, entry)
	assert.NoError(t, err)
}

// --- DailyAlertLogSent Tests ---

func TestDailyAlertLogSent_CreateAndGet(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	ctx := context.Background()
	dateStr := "2025-06-15"

	_, err := GetDailyAlertLogSent(ctx, database, dateStr)
	assert.Error(t, err)

	err = CreateDailyAlertLogSent(ctx, database, dateStr)
	assert.NoError(t, err)

	entry, err := GetDailyAlertLogSent(ctx, database, dateStr)
	assert.NoError(t, err)
	require.NotNil(t, entry)
	assert.Contains(t, entry.LogDate, dateStr)
}

func TestDailyAlertLogSent_DuplicateDate(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	ctx := context.Background()
	dateStr := "2025-06-15"

	err := CreateDailyAlertLogSent(ctx, database, dateStr)
	require.NoError(t, err)

	err = CreateDailyAlertLogSent(ctx, database, dateStr)
	assert.Error(t, err)
}

// --- DailyAlertSummary Tests ---

func TestGetDailyAlertSummary_Empty(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	ctx := context.Background()
	summary, err := GetDailyAlertSummary(ctx, database, "2025-06-15", time.UTC)
	assert.NoError(t, err)
	require.NotNil(t, summary)
	assert.Equal(t, 0, summary.TotalAlerts)
	assert.Equal(t, 0, summary.PreviousDay)
	assert.Empty(t, summary.ByType)
	assert.Empty(t, summary.ByChannel)
	assert.Empty(t, summary.ByTag)
	assert.Empty(t, summary.TopTickets)
	assert.Empty(t, summary.Skipped)
	assert.Equal(t, 0, summary.Acknowledgments.TotalAcknowledged)
}

func TestGetDailyAlertSummary_WithAlertData(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	date := "2025-06-15"

	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 100, Tag: "urgent", AlertType: "new_ticket", Timestamp: date + " 10:00:00"})
	require.NoError(t, err)
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 101, Tag: "urgent", AlertType: "sla_reply", Timestamp: date + " 11:00:00"})
	require.NoError(t, err)
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 100, Tag: "billing", AlertType: "new_ticket", Timestamp: date + " 12:00:00"})
	require.NoError(t, err)

	summary, err := GetDailyAlertSummary(ctx, database, date, time.UTC)
	assert.NoError(t, err)
	require.NotNil(t, summary)
	assert.Equal(t, 3, summary.TotalAlerts)
	assert.NotEmpty(t, summary.ByType)
	assert.NotEmpty(t, summary.ByTag)
	assert.NotEmpty(t, summary.TopTickets)
}

func TestGetDailyAlertSummary_WithSkippedAlerts(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()

	err = CreateSkippedAlert(ctx, database, &SkippedAlert{
		TicketID:   100,
		UserID:     int64(user.ID),
		Tag:        "billing",
		AlertType:  "new_ticket",
		SkipReason: SkipReasonNewTicketOutsideWindow,
	})
	require.NoError(t, err)
	err = CreateSkippedAlert(ctx, database, &SkippedAlert{
		TicketID:   200,
		UserID:     int64(user.ID),
		Tag:        "urgent",
		AlertType:  "sla_reply",
		SkipReason: SkipReasonSLADuplicate,
		MetricType: "reply_time",
		Label:      "Less than 1h remaining",
	})
	require.NoError(t, err)

	date := Now().Format("2006-01-02")
	summary, err := GetDailyAlertSummary(ctx, database, date, time.UTC)
	assert.NoError(t, err)
	require.NotNil(t, summary)
	assert.Len(t, summary.Skipped, 2)
}

func TestGetDailyAlertSummary_PreviousDayTrend(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()

	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 100, Tag: "urgent", AlertType: "new_ticket", Timestamp: "2025-06-14 10:00:00"})
	require.NoError(t, err)
	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 101, Tag: "urgent", AlertType: "new_ticket", Timestamp: "2025-06-14 11:00:00"})
	require.NoError(t, err)

	err = CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 200, Tag: "billing", AlertType: "sla_reply", Timestamp: "2025-06-15 10:00:00"})
	require.NoError(t, err)

	summary, err := GetDailyAlertSummary(ctx, database, "2025-06-15", time.UTC)
	assert.NoError(t, err)
	require.NotNil(t, summary)
	assert.Equal(t, 1, summary.TotalAlerts)
	assert.Equal(t, 2, summary.PreviousDay)
}

// --- Cleanup Tests ---

func TestClearOldSkippedAlerts(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	err = CreateSkippedAlert(ctx, database, &SkippedAlert{
		TicketID:   100,
		UserID:     int64(user.ID),
		Tag:        "billing",
		AlertType:  "new_ticket",
		SkipReason: SkipReasonNewTicketOutsideWindow,
	})
	require.NoError(t, err)

	err = ClearOldSkippedAlerts(ctx, database, 30)
	assert.NoError(t, err)
}

func TestClearOldAcknowledgmentLogs(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	ctx := context.Background()
	err := CreateAcknowledgmentLog(ctx, database, AcknowledgmentLog{
		TicketID:      100,
		SlackUserID:   "U123",
		SlackUserName: "testuser",
	})
	require.NoError(t, err)

	err = ClearOldAcknowledgmentLogs(ctx, database, 30)
	assert.NoError(t, err)
}

func TestGetAlertHistoryPaginated_OrderedByTimestampDesc(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()

	err := CreateUser(database, "test@example.com", "Test User", AdminRole, false)
	require.NoError(t, err)
	user, err := GetUserByEmail(database, "test@example.com")
	require.NoError(t, err)

	ctx := context.Background()
	timestamps := []string{
		"2025-01-01 10:00:00",
		"2025-01-03 10:00:00",
		"2025-01-02 10:00:00",
	}
	for i, ts := range timestamps {
		err = CreateAlertLog(ctx, database, AlertLog{
			UserID:    int64(user.ID),
			TicketID:  int64(100 + i),
			Tag:       "tag",
			AlertType: "new_ticket",
			Timestamp: ts,
		})
		require.NoError(t, err)
	}

	logs, _, err := GetAlertHistoryPaginated(database, user.ID, 25, 0)
	assert.NoError(t, err)
	require.Len(t, logs, 3)
	assert.Contains(t, logs[0].Timestamp, "2025-01-03")
	assert.Contains(t, logs[1].Timestamp, "2025-01-02")
	assert.Contains(t, logs[2].Timestamp, "2025-01-01")
}

// --- Timezone tests ---

func TestGetDailyAlertSummary_UsesDisplayTimezoneDay(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()
	require.NoError(t, CreateUser(database, "tz@example.com", "TZ", AdminRole, false))
	user, err := GetUserByEmail(database, "tz@example.com")
	require.NoError(t, err)
	ctx := context.Background()

	// 23:30 on Dec 14 in Los Angeles is 07:30 on Dec 15 in UTC.
	require.NoError(t, CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 1, Tag: "a", AlertType: "new_ticket", Timestamp: "2026-12-15 07:30:00"}))
	// 00:30 on Dec 14 in Los Angeles.
	require.NoError(t, CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 2, Tag: "a", AlertType: "new_ticket", Timestamp: "2026-12-14 08:30:00"}))
	// 23:30 on Dec 13 in Los Angeles: belongs to the previous day.
	require.NoError(t, CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 3, Tag: "a", AlertType: "new_ticket", Timestamp: "2026-12-14 07:30:00"}))

	la, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	summary, err := GetDailyAlertSummary(ctx, database, "2026-12-14", la)
	require.NoError(t, err)
	assert.Equal(t, 2, summary.TotalAlerts)
	assert.Equal(t, 1, summary.PreviousDay)

	utc, err := GetDailyAlertSummary(ctx, database, "2026-12-14", time.UTC)
	require.NoError(t, err)
	assert.Equal(t, 2, utc.TotalAlerts) // tickets 2 and 3
}

func TestDailyAckTimeIsIndependentOfServerZone(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()
	require.NoError(t, CreateUser(database, "ack@example.com", "Ack", AdminRole, false))
	user, err := GetUserByEmail(database, "ack@example.com")
	require.NoError(t, err)
	ctx := context.Background()

	alertAt := Now().Add(-10 * time.Minute)
	require.NoError(t, CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 7, Tag: "a", AlertType: "new_ticket", Timestamp: DBTime(alertAt)}))
	var alertID int64
	require.NoError(t, database.QueryRow(`SELECT id FROM alert_logs WHERE ticket_id = 7`).Scan(&alertID))
	_, err = database.Exec(`INSERT INTO acknowledgment_logs (alert_log_id, ticket_id, slack_user_id, slack_user_name, acknowledged_at) VALUES (?, 7, 'U1', 'Ack', ?)`,
		alertID, DBTime(alertAt.Add(5*time.Minute)))
	require.NoError(t, err)

	summary, err := GetDailyAlertSummary(ctx, database, alertAt.Format("2006-01-02"), time.UTC)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.Acknowledgments.TotalAcknowledged)
	assert.InDelta(t, 300, summary.Acknowledgments.AvgAckSeconds, 1)
}

func TestAlertsTodayUsesViewerTimezone(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()
	require.NoError(t, CreateUser(database, "today@example.com", "Today", AdminRole, false))
	user, err := GetUserByEmail(database, "today@example.com")
	require.NoError(t, err)
	ctx := context.Background()

	tokyo, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err)
	startOfTokyoDay := time.Date(Now().In(tokyo).Year(), Now().In(tokyo).Month(), Now().In(tokyo).Day(), 0, 0, 0, 0, tokyo)
	require.NoError(t, CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 1, Tag: "a", AlertType: "new_ticket", Timestamp: DBTime(startOfTokyoDay.Add(time.Minute))}))
	require.NoError(t, CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 2, Tag: "a", AlertType: "new_ticket", Timestamp: DBTime(startOfTokyoDay.Add(-time.Minute))}))

	stats, err := GetAlertHistoryStats(database, user.ID, tokyo)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.AlertsToday)
}

func TestCreateSkippedAlert_OneRowPerSkipPerDay(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()
	require.NoError(t, CreateUser(database, "skip@example.com", "Skip", AdminRole, false))
	user, err := GetUserByEmail(database, "skip@example.com")
	require.NoError(t, err)
	ctx := context.Background()

	entry := SkippedAlert{TicketID: 7, UserID: int64(user.ID), Tag: "vip", AlertType: "sla_reply", SkipReason: SkipReasonSLADuplicate, MetricType: "reply_time", Label: "BREACHED"}
	for i := 0; i < 5; i++ { // five polls see the same skip
		require.NoError(t, CreateSkippedAlert(ctx, database, &entry))
	}
	other := entry
	other.Label = "Less than 1 hour remaining"
	require.NoError(t, CreateSkippedAlert(ctx, database, &other))

	var n int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM skipped_alerts`).Scan(&n))
	assert.Equal(t, 2, n)
}

func TestHasAlertLogSince(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()
	require.NoError(t, CreateUser(database, "dedup@example.com", "D", AdminRole, false))
	user, err := GetUserByEmail(database, "dedup@example.com")
	require.NoError(t, err)
	ctx := context.Background()
	sent := Now().Add(-10 * time.Minute)
	require.NoError(t, CreateAlertLog(ctx, database, AlertLog{UserID: int64(user.ID), TicketID: 5, Tag: "t", AlertType: "ticket_update", Timestamp: DBTime(sent)}))

	ok, err := HasAlertLogSince(ctx, database, int64(user.ID), 5, "ticket_update", sent.Add(-time.Minute))
	require.NoError(t, err)
	assert.True(t, ok, "alert sent after the comment")
	ok, _ = HasAlertLogSince(ctx, database, int64(user.ID), 5, "ticket_update", sent.Add(time.Minute))
	assert.False(t, ok, "a newer comment needs a new alert")
	ok, _ = HasAlertLogSince(ctx, database, int64(user.ID), 5, "new_ticket", time.Time{})
	assert.False(t, ok)
}

func TestClearExpiredSLAAlertCache_FollowsMaxBreachAge(t *testing.T) {
	database := setupTestDB(t)
	defer func() { _ = database.Close() }()
	require.NoError(t, CreateUser(database, "exp@example.com", "E", AdminRole, false))
	user, err := GetUserByEmail(database, "exp@example.com")
	require.NoError(t, err)
	ctx := context.Background()
	add := func(ticket int64, breach time.Time) {
		require.NoError(t, CreateSLAAlertCache(ctx, database, &SLAAlertCache{UserID: int64(user.ID), TicketID: ticket, AlertType: "sla_reply", MetricType: "reply_time", BreachAt: breach, Label: "BREACHED"}))
	}
	add(1, Now().Add(-4*24*time.Hour)) // breached 4 days ago
	add(2, Now().Add(-30*time.Hour))   // breached 30 hours ago
	add(3, Now().Add(2*time.Hour))     // still counting down

	// Max breach age 72h: the 30-hour-old breach is still alerting, so its
	// de-dup entry must survive (a fixed 24h expiry re-sent BREACHED daily).
	require.NoError(t, ClearExpiredSLAAlertCache(ctx, database, 72*time.Hour))
	_, err = GetSLAAlertCache(ctx, database, user.ID, 1, "sla_reply", "reply_time")
	assert.Error(t, err, "4-day-old breach is past the max age")
	_, err = GetSLAAlertCache(ctx, database, user.ID, 2, "sla_reply", "reply_time")
	assert.NoError(t, err)
	_, err = GetSLAAlertCache(ctx, database, user.ID, 3, "sla_reply", "reply_time")
	assert.NoError(t, err)
}
