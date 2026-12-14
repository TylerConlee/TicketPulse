package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/TylerConlee/TicketPulse/models"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testNow = time.Date(2026, 12, 11, 18, 0, 0, 0, time.UTC)

func TestScoreAccount_HealthyByDefault(t *testing.T) {
	r := ScoreAccount(&AccountActivity{OpenTickets: 1, Tickets30d: 2, Tickets90dBefore: 6, LastTicketAt: testNow.AddDate(0, 0, -3), HasTicketHistory: true},
		defaultWeights(), 60, testNow)
	assert.Equal(t, 100, r.Score)
	assert.Equal(t, BandHealthy, r.Band)
	assert.Empty(t, r.Signals)
	assert.Equal(t, -1, r.DaysToRenewal)
}

func TestScoreAccount_RiskSignalsAndCaps(t *testing.T) {
	w := DefaultHealthWeights()
	r := ScoreAccount(&AccountActivity{
		OpenTickets: 6, UrgentOpen: 5, // 5*8=40, capped 24
		BadCSAT90d: 1, GoodCSAT90d: 1, // -10, +2
		SLABreaches30d: 2,                       // -12
		Tickets30d:     12, Tickets90dBefore: 9, // spike: 12 > 2*3 -> -10
		LastTicketAt: testNow, HasTicketHistory: true,
	}, &w, 60, testNow)
	assert.Equal(t, 100-24-10+2-12-10, r.Score)
	assert.Equal(t, BandAtRisk, r.Band)
	assert.True(t, r.VolumeSpike)
	keys := map[string]int{}
	for _, s := range r.Signals {
		keys[s.Key] = s.Points
	}
	assert.Equal(t, -24, keys["urgent_open"], "capped")
	assert.Equal(t, 2, keys["good_csat"])
	_, hasBacklog := keys["backlog"]
	assert.False(t, hasBacklog, "1 non-urgent open ticket is not a backlog")
}

func TestScoreAccount_SilenceAndRenewal(t *testing.T) {
	r := ScoreAccount(&AccountActivity{
		LastTicketAt: testNow.AddDate(0, 0, -75), HasTicketHistory: true,
		RenewalDate: testNow.AddDate(0, 0, 45), RenewalWindowDays: 90, UrgentOpen: 3, OpenTickets: 3,
	}, defaultWeights(), 60, testNow)
	assert.True(t, r.SilenceFlagged)
	assert.Equal(t, 75, r.DaysSinceLast)
	assert.Equal(t, 45, r.DaysToRenewal)
	assert.True(t, r.InRenewal)
	assert.Equal(t, 100-24-10, r.Score)
	assert.Equal(t, BandWatch, r.Band)
	assert.True(t, r.RenewalAtRisk)

	r = ScoreAccount(&AccountActivity{RenewalDate: testNow.AddDate(0, 0, 200)}, defaultWeights(), 60, testNow)
	assert.False(t, r.InRenewal)
	assert.False(t, r.SilenceFlagged, "no history means no silence flag")
}

func TestParseRenewalDate(t *testing.T) {
	for _, v := range []string{"2027-03-31", "03/31/2027", "2027-03-31T00:00:00Z", "March 31, 2027"} {
		d, ok := ParseRenewalDate(v)
		require.True(t, ok, v)
		assert.Equal(t, time.March, d.Month(), v)
	}
	_, ok := ParseRenewalDate("next spring")
	assert.False(t, ok)
}

func TestOrgFieldParsing(t *testing.T) {
	o := ZOrganization{OrganizationFields: map[string]interface{}{"arr": "$120,500.00", "num": 99.5, "tier": "enterprise", "nil": nil}}
	assert.Equal(t, 120500.0, o.FieldNumber("arr"))
	assert.Equal(t, 99.5, o.FieldNumber("num"))
	assert.Equal(t, "enterprise", o.FieldString("tier"))
	assert.Equal(t, "", o.FieldString("nil"))
	assert.Equal(t, "", o.FieldString(""))
}

// --- end-to-end sync ---

type recordingNotifier struct {
	mu   sync.Mutex
	msgs map[string][]string
}

func (n *recordingNotifier) PostBlockMessage(channel string, blocks ...slack.Block) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.msgs == nil {
		n.msgs = map[string][]string{}
	}
	var parts []string
	for _, b := range blocks {
		if s, ok := b.(*slack.SectionBlock); ok && s.Text != nil {
			parts = append(parts, s.Text.Text)
		}
	}
	n.msgs[channel] = append(n.msgs[channel], strings.Join(parts, "\n"))
	return nil
}

func (n *recordingNotifier) all(channel string) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.msgs[channel]...)
}

type fakeCSZendesk struct {
	mu        sync.Mutex
	tickets   [][]map[string]interface{} // pages served in order
	served    int
	sawCursor []string
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func (f *fakeCSZendesk) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/tokens":
			_, _ = io.WriteString(w, `{"access_token":"cs-token","expires_in":1800}`)
		case "/api/v2/organizations.json":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"organizations": []map[string]interface{}{
					{"id": 1, "name": "Acme", "tags": []string{"enterprise"}, "organization_fields": map[string]interface{}{
						"renewal": time.Now().AddDate(0, 0, 30).Format("2006-01-02"), "arr": "250000", "tier": "Enterprise", "csm": "owner@example.com"}},
					{"id": 2, "name": "Globex", "organization_fields": map[string]interface{}{}},
				},
				"meta": map[string]interface{}{"has_more": false},
			})
		case "/api/v2/incremental/tickets/cursor.json":
			f.mu.Lock()
			f.sawCursor = append(f.sawCursor, r.URL.Query().Get("cursor"))
			page := []map[string]interface{}{}
			if f.served < len(f.tickets) {
				page = f.tickets[f.served]
			}
			f.served++
			n := f.served
			f.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"tickets": page, "after_cursor": fmt.Sprintf("c%d", n), "end_of_stream": true})
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func ticket(id, org int64, status, priority, csat string, created time.Time, tags ...string) map[string]interface{} {
	return map[string]interface{}{
		"id": id, "organization_id": org, "status": status, "priority": priority, "tags": tags,
		"created_at": ts(created), "updated_at": ts(created.Add(time.Hour)),
		"satisfaction_rating": map[string]interface{}{"score": csat},
	}
}

func setupCS(t *testing.T) (db.Database, *ConfigCache) {
	models.InitEncryption([]byte("0123456789abcdef0123456789abcdef"))
	database := db.InitDB(":memory:")
	t.Cleanup(func() { _ = database.Close() })
	cc := NewConfigCache(database, time.Minute)
	for k, v := range map[string]string{
		CfgZendeskSubdomain: "acme", CfgZendeskOAuthClientID: "id", CfgZendeskOAuthClientSecret: "secret",
	} {
		require.NoError(t, cc.Set(k, v))
	}
	cfg := DefaultCustomerSuccessSettings()
	cfg.Enabled = true
	cfg.RenewalDateField, cfg.ContractValueField, cfg.TierField, cfg.OwnerField = "renewal", "arr", "tier", "csm"
	cfg.AlertChannelID = "C-CS"
	cfg.EscalationTags = []string{"escalated"}
	require.NoError(t, cc.Set(CfgCSSettings, cfg.JSON()))
	require.NoError(t, models.CreateUser(database, "owner@example.com", "Olive Owner", models.AgentRole, false))
	return database, cc
}

func TestCSService_SyncScoresAndAlerts(t *testing.T) {
	now := time.Now()
	fz := &fakeCSZendesk{tickets: [][]map[string]interface{}{
		{ // initial backfill
			ticket(100, 1, "open", "urgent", "", now.AddDate(0, 0, -2), "escalated"),
			ticket(101, 1, "solved", "normal", "bad", now.AddDate(0, 0, -20)),
			ticket(102, 2, "solved", "normal", "good", now.AddDate(0, 0, -10)),
		},
		{ // next cycle: a brand-new ticket for Acme
			ticket(103, 1, "new", "high", "", now.Add(-5*time.Minute)),
		},
	}}
	srv := httptest.NewServer(fz.handler(t))
	defer srv.Close()
	t.Setenv("ZENDESK_BASE_URL", srv.URL)
	resetOAuthTokenCache()

	database, cc := setupCS(t)
	notifier := &recordingNotifier{}
	svc := NewCSService(database, cc, notifier)
	ctx := context.Background()

	res := svc.SyncOnce(ctx)
	require.Empty(t, res.Err)
	assert.True(t, res.Backfilling)
	assert.Equal(t, 2, res.Orgs)
	assert.Equal(t, 3, res.TicketsSeen)
	assert.Equal(t, 2, res.AccountsRated)

	acme, err := models.GetCSAccount(ctx, database, 1)
	require.NoError(t, err)
	assert.Equal(t, 250000.0, acme.ContractValue)
	assert.Equal(t, "Enterprise", acme.Tier)
	assert.Equal(t, "owner@example.com", acme.OwnerRef)
	assert.True(t, acme.Score.Valid)
	assert.Equal(t, int64(100-8-8-10), acme.Score.Int64, "urgent open, escalation, bad CSAT")

	// Acme renews in 30 days: renewal alert to the CS channel (owner has no Slack ID).
	cs := notifier.all("C-CS")
	require.Len(t, cs, 1)
	assert.Contains(t, cs[0], "*Acme* renews in 30 days")

	// Watch Acme on its own channel; the next sync's new ticket alerts there.
	require.NoError(t, models.SetAccountWatch(ctx, database, 1, true, "C-ACME", "acme-alerts"))
	res = svc.SyncOnce(ctx)
	require.Empty(t, res.Err)
	assert.False(t, res.Backfilling)
	assert.Equal(t, "c1", fz.sawCursor[1], "second sync resumes from the saved cursor")
	acmeMsgs := notifier.all("C-ACME")
	require.Len(t, acmeMsgs, 1)
	assert.Contains(t, acmeMsgs[0], "New ticket from watched account *Acme*")
	assert.Contains(t, acmeMsgs[0], "#103")

	// Re-running doesn't repeat alerts.
	svc.SyncOnce(ctx)
	assert.Len(t, notifier.all("C-ACME"), 1)
	assert.Len(t, notifier.all("C-CS"), 1)

	// Scoring one account (the account page) matches scoring them all.
	cfg := LoadCustomerSuccessSettings(cc.Get)
	all, err := BuildScoredAccounts(ctx, database, cfg, now)
	require.NoError(t, err)
	for i := range all {
		one, err := BuildScoredAccount(ctx, database, cfg, now, all[i].OrgID)
		require.NoError(t, err)
		assert.Equal(t, all[i].Health, one.Health, "org %d", all[i].OrgID)
		assert.Equal(t, *all[i].Activity, *one.Activity, "org %d", all[i].OrgID)
	}
	_, err = BuildScoredAccount(ctx, database, cfg, now, 999)
	assert.Error(t, err)

	scores, err := models.GetScoresOn(ctx, database, now)
	require.NoError(t, err)
	latest, err := models.GetCSAccount(ctx, database, 1)
	require.NoError(t, err)
	assert.Equal(t, int(latest.Score.Int64), scores[1])
	assert.Len(t, scores, 2)
}

func TestCSService_BackfillDoesNotAlertOldTickets(t *testing.T) {
	now := time.Now()
	fz := &fakeCSZendesk{tickets: [][]map[string]interface{}{{ticket(200, 2, "new", "normal", "", now.Add(-time.Minute))}}}
	srv := httptest.NewServer(fz.handler(t))
	defer srv.Close()
	t.Setenv("ZENDESK_BASE_URL", srv.URL)
	resetOAuthTokenCache()

	database, cc := setupCS(t)
	require.NoError(t, models.SetAccountWatch(context.Background(), database, 2, true, "C-GLOBEX", ""))
	notifier := &recordingNotifier{}
	res := NewCSService(database, cc, notifier).SyncOnce(context.Background())
	require.Empty(t, res.Err)
	assert.Empty(t, notifier.all("C-GLOBEX"), "first (backfill) sync must not alert")
}

func TestDigestBlocks(t *testing.T) {
	database, _ := setupCS(t)
	owner := &models.User{ID: 1, Name: "Olive"}
	accts := []ScoredAccount{
		{CSAccountRow: models.CSAccountRow{CSOrg: models.CSOrg{OrgID: 1, Name: "Acme"}}, Health: HealthResult{Score: 40, Band: BandAtRisk, InRenewal: true, DaysToRenewal: 20}},
		{CSAccountRow: models.CSAccountRow{CSOrg: models.CSOrg{OrgID: 2, Name: "Globex"}}, Health: HealthResult{Score: 95, Band: BandHealthy}},
	}
	blocks := BuildDigestBlocks(context.Background(), database, owner, accts, time.Now())
	var text []string
	for _, b := range blocks {
		if s, ok := b.(*slack.SectionBlock); ok {
			text = append(text, s.Text.Text)
		}
	}
	joined := strings.Join(text, "\n")
	assert.Contains(t, joined, "*1* at risk")
	assert.Contains(t, joined, "Acme")
	assert.NotContains(t, joined, "Globex", "healthy accounts outside renewal are left out")
}

// defaultWeights returns a fresh copy of the default weights for ScoreAccount.
func defaultWeights() *HealthWeights {
	w := DefaultHealthWeights()
	return &w
}
