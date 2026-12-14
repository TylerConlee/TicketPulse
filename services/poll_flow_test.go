package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/testutil"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSlack records chat.postMessage calls.
type fakeSlack struct {
	mu   sync.Mutex
	msgs []postedMessage
}

type postedMessage struct {
	Channel string
	Text    string // all block text joined
}

func (f *fakeSlack) handler(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	var blocks []map[string]interface{}
	_ = json.Unmarshal([]byte(r.Form.Get("blocks")), &blocks)
	raw, _ := json.Marshal(blocks)
	f.mu.Lock()
	f.msgs = append(f.msgs, postedMessage{Channel: r.Form.Get("channel"), Text: string(raw)})
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true,"channel":"C","ts":"1.1"}`))
}

func (f *fakeSlack) take() []postedMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.msgs
	f.msgs = nil
	return out
}

func (f *fakeSlack) toChannel(msgs []postedMessage, ch string) []postedMessage {
	var out []postedMessage
	for _, m := range msgs {
		if m.Channel == ch {
			out = append(out, m)
		}
	}
	return out
}

// fakePollZendesk serves the searches, comments and users one poll needs.
// Tests set what each search returns before each cycle.
type fakePollZendesk struct {
	mu       sync.Mutex
	open     []map[string]interface{} // status<pending search, with slas
	updated  []map[string]interface{} // updated>… search
	comments map[int64][]fakeComment
	roles    map[int64]string
}

func (f *fakePollZendesk) set(open, updated []map[string]interface{}) {
	f.mu.Lock()
	f.open, f.updated = open, updated
	f.mu.Unlock()
}

func (f *fakePollZendesk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/api/v2/search.json":
		q := r.URL.Query().Get("query")
		res := f.updated
		if strings.Contains(q, "status<pending") {
			res = f.open
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": res, "count": len(res)})
	case strings.HasSuffix(r.URL.Path, "/comments.json"):
		var id int64
		_, _ = fmt.Sscanf(r.URL.Path, "/api/v2/tickets/%d/comments.json", &id)
		cs := append([]fakeComment(nil), f.comments[id]...)
		for i, j := 0, len(cs)-1; i < j; i, j = i+1, j-1 { // newest first
			cs[i], cs[j] = cs[j], cs[i]
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"comments": cs})
	case strings.HasPrefix(r.URL.Path, "/api/v2/users/"):
		var id int64
		_, _ = fmt.Sscanf(r.URL.Path, "/api/v2/users/%d.json", &id)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"user": User{ID: id, Name: fmt.Sprintf("User %d", id), Role: f.roles[id]}})
	default:
		_ = json.NewEncoder(w).Encode(map[string]interface{}{})
	}
}

func fakeTicket(id int64, created, updated time.Time, metrics ...map[string]interface{}) map[string]interface{} {
	t := map[string]interface{}{
		"id": id, "subject": fmt.Sprintf("Ticket %d", id), "status": "open", "priority": "normal",
		"requester_id": 2, "tags": []string{"vip"},
		"created_at": created.UTC().Format(time.RFC3339), "updated_at": updated.UTC().Format(time.RFC3339),
	}
	if len(metrics) > 0 {
		t["slas"] = map[string]interface{}{"policy_metrics": metrics}
	}
	return t
}

func replyMetric(breach time.Time) map[string]interface{} {
	return map[string]interface{}{"metric": "next_reply_time", "stage": "active", "breach_at": breach.UTC().Format(time.RFC3339)}
}

// TestPollOnce_TwoCycles drives the real poller across two polls against fake
// Zendesk and Slack APIs: new tickets created between polls (and indexed
// late), a customer reply hidden behind an internal note, SLA de-duplication
// and the search overlap must all behave.
func TestPollOnce_TwoCycles(t *testing.T) {
	database := testutil.SetupTestDB()
	defer func() { _ = database.Close() }()
	models.InitEncryption([]byte("0123456789abcdef0123456789abcdef"))
	for k, v := range map[string]string{
		CfgZendeskSubdomain: "acme", CfgZendeskAuthMode: ZendeskAuthModeAPIToken,
		CfgZendeskEmail: "bot@acme.test", CfgZendeskAPIKey: "tok",
	} {
		require.NoError(t, models.SetConfiguration(database, k, v))
	}
	require.NoError(t, models.CreateUser(database, "agent@acme.test", "Agent", models.AgentRole, false))
	user, err := models.GetUserByEmail(database, "agent@acme.test")
	require.NoError(t, err)
	for _, r := range []struct{ ch, typ string }{{"C-NEW", AlertTypeNewTicket}, {"C-UPD", AlertTypeTicketUpdate}, {"C-SLA", AlertTypeSLAReply}} {
		require.NoError(t, models.CreateTagAlert(database, user.ID, "vip", r.ch, r.ch, r.typ))
	}

	zd := &fakePollZendesk{comments: map[int64][]fakeComment{}, roles: map[int64]string{1: "agent", 2: "end-user"}}
	zdSrv := httptest.NewServer(zd)
	defer zdSrv.Close()
	t.Setenv("ZENDESK_BASE_URL", zdSrv.URL)
	sl := &fakeSlack{}
	slSrv := httptest.NewServer(http.HandlerFunc(sl.handler))
	defer slSrv.Close()
	slackSvc := &SlackService{client: slack.New("xoxb-test", slack.OptionAPIURL(slSrv.URL+"/"))}

	// The poller runs on the mock clock; alert logs are stamped with the real
	// time. Start 20 minutes in the past so every cycle stays behind real time,
	// as it would in production (alerts are logged after the events they report).
	t0 := time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Second)
	clock := NewMockClock(t0)
	ps := NewPollingServiceWithClock(database, nil, slackSvc, clock, nil)
	ctx := context.Background()

	// --- Cycle 1 (t0) ---
	// #1 was created a minute ago; #2 has a next-reply SLA breaching in 50 min.
	breach := t0.Add(50 * time.Minute)
	zd.set(
		[]map[string]interface{}{fakeTicket(2, t0.Add(-3*time.Hour), t0.Add(-2*time.Hour), replyMetric(breach))},
		[]map[string]interface{}{fakeTicket(1, t0.Add(-time.Minute), t0.Add(-time.Minute))},
	)
	res := ps.PollOnce(ctx)
	require.NoError(t, res.Error)
	msgs := sl.take()
	assert.Len(t, sl.toChannel(msgs, "C-NEW"), 1, "new ticket #1")
	assert.Len(t, sl.toChannel(msgs, "C-SLA"), 1, "SLA warning for #2")
	assert.Empty(t, sl.toChannel(msgs, "C-UPD"))
	assert.True(t, ps.GetLastPollTime().Equal(t0), "next poll covers changes since this poll STARTED")

	// --- Cycle 2 (t0 + 5m40s: 5 minute sleep + a 40s poll) ---
	t1 := t0.Add(5*time.Minute + 40*time.Second)
	clock.Set(t1)
	// #3 was created 10s after cycle 1's search but only indexed now; it is
	// older than "5 minutes ago" at t1, which the old check would have dropped.
	// #1 shows up again inside the search overlap. On #2 the customer replied,
	// then a trigger added an internal note.
	zd.mu.Lock()
	zd.comments[2] = []fakeComment{
		{ID: 1, Public: true, AuthorID: 2, CreatedAt: t0.Add(-3 * time.Hour)},
		{ID: 2, Public: true, AuthorID: 1, CreatedAt: t0.Add(-2 * time.Hour)},
		{ID: 3, Public: true, AuthorID: 2, CreatedAt: t1.Add(-2 * time.Minute)},
		{ID: 4, Public: false, AuthorID: 1, CreatedAt: t1.Add(-time.Minute)},
	}
	zd.mu.Unlock()
	zd.set(
		[]map[string]interface{}{fakeTicket(2, t0.Add(-3*time.Hour), t1.Add(-time.Minute), replyMetric(breach))},
		[]map[string]interface{}{
			fakeTicket(1, t0.Add(-time.Minute), t0.Add(-time.Minute)),
			fakeTicket(3, t0.Add(10*time.Second), t0.Add(10*time.Second)),
			fakeTicket(2, t0.Add(-3*time.Hour), t1.Add(-time.Minute), replyMetric(breach)),
		},
	)
	res = ps.PollOnce(ctx)
	require.NoError(t, res.Error)
	msgs = sl.take()
	newAlerts := sl.toChannel(msgs, "C-NEW")
	require.Len(t, newAlerts, 1, "only #3 is new; #1 was already alerted")
	assert.Contains(t, newAlerts[0].Text, "(#3)")
	upd := sl.toChannel(msgs, "C-UPD")
	require.Len(t, upd, 1, "customer reply on #2 behind an internal note")
	assert.Contains(t, upd[0].Text, "(#2)")
	assert.Empty(t, sl.toChannel(msgs, "C-SLA"), "same SLA countdown and tier: de-duplicated")

	// --- Cycle 3: nothing changed; nothing is re-sent ---
	clock.Set(t1.Add(5 * time.Minute))
	res = ps.PollOnce(ctx)
	require.NoError(t, res.Error)
	assert.Empty(t, sl.take())

}
