package services

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewCommentFetcher(t *testing.T) {
	// Create a minimal ZendeskClient for testing
	zc := &ZendeskClient{}

	fetcher := NewCommentFetcher(zc, 5)

	assert.NotNil(t, fetcher)
	assert.Equal(t, 5, fetcher.workerCount)
	assert.Equal(t, zc, fetcher.zc)
}

func TestNewCommentFetcherWithRateLimit(t *testing.T) {
	zc := &ZendeskClient{}
	rateLimit := 50 * time.Millisecond

	fetcher := NewCommentFetcherWithRateLimit(zc, 3, rateLimit)

	assert.NotNil(t, fetcher)
	assert.Equal(t, 3, fetcher.workerCount)
	assert.Equal(t, rateLimit, fetcher.rateLimit)
}

func TestCommentFetcher_FetchBatch_Empty(t *testing.T) {
	zc := &ZendeskClient{}
	fetcher := NewCommentFetcherWithRateLimit(zc, 3, 10*time.Millisecond)

	result := fetcher.FetchBatch(context.Background(), []int64{})

	assert.NotNil(t, result)
	assert.Empty(t, result)
}

func TestCommentInfo_Fields(t *testing.T) {
	now := time.Now()
	info := CommentInfo{
		TicketID:              12345,
		LastPublicCommentTime: now,
		IsEndUser:             true,
		Error:                 nil,
	}

	assert.Equal(t, int64(12345), info.TicketID)
	assert.Equal(t, now, info.LastPublicCommentTime)
	assert.True(t, info.IsEndUser)
	assert.Nil(t, info.Error)
}

func TestCommentFetcher_ContextCancellation(t *testing.T) {
	zc := &ZendeskClient{}
	fetcher := NewCommentFetcherWithRateLimit(zc, 2, 100*time.Millisecond)

	// Create a cancelled context
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	result := fetcher.FetchBatch(ctx, []int64{12345})[12345]

	assert.Equal(t, int64(12345), result.TicketID)
	assert.Error(t, result.Error)
	assert.Equal(t, context.Canceled, result.Error)
}

func TestCommentFetcher_FetchBatch(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	f := &fakeCommentsZendesk{roles: map[int64]string{1: "agent", 2: "end-user"}}
	f.comments = []fakeComment{{ID: 1, Public: true, AuthorID: 2, CreatedAt: now.Add(-time.Minute)}}
	zc := newFakeZendeskClient(t, f)

	got := NewCommentFetcherWithRateLimit(zc, 3, time.Millisecond).FetchBatch(context.Background(), []int64{10, 11, 12})
	require.Len(t, got, 3)
	for id, info := range got {
		require.NoError(t, info.Error, id)
		assert.True(t, info.IsEndUser)
		assert.Equal(t, now.Add(-time.Minute), info.LastPublicCommentTime.UTC())
	}
}
