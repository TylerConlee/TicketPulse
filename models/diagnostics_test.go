package models

import (
	"context"
	"testing"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiagnosticsQueries(t *testing.T) {
	database := db.InitDB(":memory:")
	defer func() { _ = database.Close() }()
	ctx := context.Background()

	require.NoError(t, CreateUser(database, "a@example.com", "A", AdminRole, false))
	u, err := GetUserByEmail(database, "a@example.com")
	require.NoError(t, err)

	for i := 0; i < 3; i++ { // three tickets (repeats of one skip collapse to one row per day)
		require.NoError(t, CreateSkippedAlert(ctx, database, &SkippedAlert{TicketID: int64(10 + 2*i), UserID: int64(u.ID), Tag: "vip", AlertType: "sla_reply", SkipReason: SkipReasonSLADuplicate}))
	}
	require.NoError(t, CreateSkippedAlert(ctx, database, &SkippedAlert{TicketID: 11, UserID: int64(u.ID), Tag: "vip", AlertType: "new_ticket", SkipReason: SkipReasonNewTicketOutsideWindow}))

	counts, err := GetSkippedAlertReasonCounts(database, 7)
	require.NoError(t, err)
	require.Len(t, counts, 2)
	assert.Equal(t, SkipReasonSLADuplicate, counts[0].Reason)
	assert.Equal(t, 3, counts[0].Count)
	assert.NotEmpty(t, counts[0].Description)

	rows, total, err := GetRecentSkippedAlerts(database, SkipReasonSLADuplicate, 0, 2, 0)
	require.NoError(t, err)
	assert.Equal(t, 3, total)
	assert.Len(t, rows, 2)
	assert.Equal(t, "a@example.com", rows[0].UserEmail)

	rows, total, err = GetRecentSkippedAlerts(database, "", 11, 50, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	assert.Equal(t, int64(11), rows[0].TicketID)

	require.NoError(t, CreateAlertLog(ctx, database, AlertLog{UserID: int64(u.ID), TicketID: 10, Tag: "vip", AlertType: "sla_reply",
		Timestamp: time.Now().UTC().Add(-10 * time.Minute).Format("2006-01-02 15:04:05")}))
	al, err := GetMostRecentAlertLogByTicketID(database, 10)
	require.NoError(t, err)
	require.NoError(t, CreateAcknowledgmentLog(ctx, database, AcknowledgmentLog{AlertLogID: &al.ID, TicketID: 10, SlackUserID: "U1", SlackUserName: "pat"}))

	acks, err := GetRecentAcknowledgments(database, 10)
	require.NoError(t, err)
	require.Len(t, acks, 1)
	assert.Equal(t, "sla_reply", acks[0].AlertType)
	assert.InDelta(t, 600, acks[0].SecondsToAck, 5)

	leaders, err := GetAcknowledgmentLeaders(database, 30)
	require.NoError(t, err)
	require.Len(t, leaders, 1)
	assert.Equal(t, 1, leaders[0].Count)

	vol, err := GetAlertVolumeByType(database, 7)
	require.NoError(t, err)
	require.Len(t, vol, 1)
	assert.Equal(t, 1, vol[0].Count)
}
