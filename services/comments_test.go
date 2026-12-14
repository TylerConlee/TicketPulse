package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeComment struct {
	ID        int64     `json:"id"`
	Public    bool      `json:"public"`
	AuthorID  int64     `json:"author_id"`
	CreatedAt time.Time `json:"created_at"`
}

// fakeCommentsZendesk serves one ticket's comments with offset pagination,
// honouring sort_order and include=users, and counts requests by kind.
type fakeCommentsZendesk struct {
	comments     []fakeComment
	roles        map[int64]string
	commentCalls int32
	userCalls    int32
}

func (f *fakeCommentsZendesk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.Contains(r.URL.Path, "/comments.json"):
		atomic.AddInt32(&f.commentCalls, 1)
		cs := append([]fakeComment(nil), f.comments...)
		sort.Slice(cs, func(i, j int) bool { return cs[i].CreatedAt.Before(cs[j].CreatedAt) })
		if r.URL.Query().Get("sort_order") == "desc" {
			sort.Slice(cs, func(i, j int) bool { return cs[i].CreatedAt.After(cs[j].CreatedAt) })
		}
		per := 100
		_, _ = fmt.Sscanf(r.URL.Query().Get("per_page"), "%d", &per)
		page := 1
		_, _ = fmt.Sscanf(r.URL.Query().Get("page"), "%d", &page)
		start := (page - 1) * per
		if start > len(cs) {
			start = len(cs)
		}
		end := start + per
		if end > len(cs) {
			end = len(cs)
		}
		out := map[string]interface{}{"comments": cs[start:end], "next_page": nil}
		if end < len(cs) {
			q := r.URL.Query()
			q.Set("page", fmt.Sprint(page+1))
			out["next_page"] = "http://" + r.Host + r.URL.Path + "?" + q.Encode()
		}
		if strings.Contains(r.URL.Query().Get("include"), "users") {
			var users []User
			seen := map[int64]bool{}
			for _, c := range cs[start:end] {
				if !seen[c.AuthorID] {
					seen[c.AuthorID] = true
					users = append(users, User{ID: c.AuthorID, Role: f.roles[c.AuthorID]})
				}
			}
			out["users"] = users
		}
		_ = json.NewEncoder(w).Encode(out)
	case strings.Contains(r.URL.Path, "/users/"):
		atomic.AddInt32(&f.userCalls, 1)
		var id int64
		_, _ = fmt.Sscanf(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], "%d.json", &id)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"user": User{ID: id, Role: f.roles[id]}})
	default:
		http.NotFound(w, r)
	}
}

func newFakeZendeskClient(t *testing.T, h http.Handler) *ZendeskClient {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	t.Setenv("ZENDESK_BASE_URL", srv.URL)
	zc, err := NewZendeskClientFromSettings(&ZendeskSettings{
		Subdomain: "acme", Mode: ZendeskAuthModeAPIToken, Email: "a@acme.test", APIToken: "tok",
	}, nil, &http.Client{})
	require.NoError(t, err)
	return zc
}

// A customer reply followed by an internal note (triggers, macros, AutoMax)
// must still count as the latest public comment.
func TestLastPublicComment_EndUserReplyThenInternalNote(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	f := &fakeCommentsZendesk{
		roles: map[int64]string{1: "agent", 2: "end-user"},
		comments: []fakeComment{
			{ID: 1, Public: true, AuthorID: 2, CreatedAt: now.Add(-2 * time.Hour)},
			{ID: 2, Public: true, AuthorID: 1, CreatedAt: now.Add(-90 * time.Minute)},
			{ID: 3, Public: true, AuthorID: 2, CreatedAt: now.Add(-3 * time.Minute)},
			{ID: 4, Public: false, AuthorID: 1, CreatedAt: now.Add(-2 * time.Minute)},
		},
	}
	zc := newFakeZendeskClient(t, f)

	ts, isEndUser, err := zc.GetLastPublicCommentTime(context.Background(), 99)
	require.NoError(t, err)
	assert.True(t, isEndUser)
	assert.Equal(t, now.Add(-3*time.Minute), ts.UTC())
}

func TestLastPublicComment_OneCallRegardlessOfHistory(t *testing.T) {
	now := time.Now().UTC()
	f := &fakeCommentsZendesk{roles: map[int64]string{2: "end-user"}}
	for i := 0; i < 150; i++ {
		f.comments = append(f.comments, fakeComment{ID: int64(i + 1), Public: true, AuthorID: 2, CreatedAt: now.Add(time.Duration(i-150) * time.Minute)})
	}
	zc := newFakeZendeskClient(t, f)

	ts, isEndUser, err := zc.GetLastPublicCommentTime(context.Background(), 99)
	require.NoError(t, err)
	assert.True(t, isEndUser)
	assert.WithinDuration(t, now.Add(-time.Minute), ts, time.Second)
	assert.EqualValues(t, 1, atomic.LoadInt32(&f.commentCalls), "newest comments come first")
	assert.EqualValues(t, 0, atomic.LoadInt32(&f.userCalls), "authors are side-loaded")
}

func TestLastPublicComment_SkipsAPageOfInternalNotes(t *testing.T) {
	now := time.Now().UTC()
	f := &fakeCommentsZendesk{roles: map[int64]string{1: "agent", 2: "end-user"}}
	f.comments = append(f.comments, fakeComment{ID: 1, Public: true, AuthorID: 2, CreatedAt: now.Add(-time.Hour)})
	for i := 0; i < 15; i++ { // more notes than one page holds
		f.comments = append(f.comments, fakeComment{ID: int64(i + 2), Public: false, AuthorID: 1, CreatedAt: now.Add(time.Duration(i-15) * time.Minute)})
	}
	zc := newFakeZendeskClient(t, f)

	ts, isEndUser, err := zc.GetLastPublicCommentTime(context.Background(), 99)
	require.NoError(t, err)
	assert.True(t, isEndUser)
	assert.WithinDuration(t, now.Add(-time.Hour), ts, time.Second)
	assert.EqualValues(t, 2, atomic.LoadInt32(&f.commentCalls))
}

func TestLastPublicComment_OnlyInternalNotes(t *testing.T) {
	f := &fakeCommentsZendesk{
		roles:    map[int64]string{1: "agent"},
		comments: []fakeComment{{ID: 1, Public: false, AuthorID: 1, CreatedAt: time.Now()}},
	}
	zc := newFakeZendeskClient(t, f)
	_, _, err := zc.GetLastPublicCommentTime(context.Background(), 99)
	assert.ErrorContains(t, err, "no public comments")
}

// Trigger and automation comments use author_id -1; a public one is the latest
// word but not the customer's, and must not fail the lookup.
func TestLastPublicComment_SystemAuthor(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	f := &fakeCommentsZendesk{
		roles: map[int64]string{2: "end-user"},
		comments: []fakeComment{
			{ID: 1, Public: true, AuthorID: 2, CreatedAt: now.Add(-time.Hour)},
			{ID: 2, Public: true, AuthorID: -1, CreatedAt: now.Add(-time.Minute)},
		},
	}
	zc := newFakeZendeskClient(t, f)
	ts, isEndUser, err := zc.GetLastPublicCommentTime(context.Background(), 99)
	require.NoError(t, err)
	assert.False(t, isEndUser)
	assert.Equal(t, now.Add(-time.Minute), ts.UTC())
	assert.EqualValues(t, 0, atomic.LoadInt32(&f.userCalls))
}
