package services

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/TylerConlee/TicketPulse/models"
	"github.com/slack-go/slack"
)

const (
	cfgCSTicketCursor = "cs_ticket_cursor"
	cfgCSLastOrgSync  = "cs_last_org_sync"
	cfgCSLastSync     = "cs_last_sync"

	csSyncInterval    = 5 * time.Minute
	csOrgSyncInterval = time.Hour
	csMaxPagesPerRun  = 25
)

// Account alert kinds (cs_alert_log.kind).
const (
	CSAlertNewTicket  = "new_ticket"
	CSAlertHealthDrop = "health_drop"
	CSAlertSilence    = "silence"
	CSAlertRenewal    = "renewal"
	CSAlertDigest     = "digest"
)

// CSNotifier is the subset of Slack used by Customer Success alerts.
type CSNotifier interface {
	PostBlockMessage(channelID string, blocks ...slack.Block) error
}

// CSService syncs organizations and ticket metadata, scores account health, and
// sends account alerts and digests.
type CSService struct {
	db          db.Database
	configCache *ConfigCache
	notifier    CSNotifier
	clock       Clock
	httpClient  *http.Client

	mu          sync.Mutex
	lastResult  CSSyncResult
	lastOrgSync time.Time
}

// CSSyncResult summarizes the latest sync for the UI.
type CSSyncResult struct {
	At            time.Time
	Orgs          int
	TicketsSeen   int
	AccountsRated int
	AlertsSent    int
	Err           string
	Backfilling   bool
}

// NewCSService constructs the service. notifier may be nil (alerts are skipped).
func NewCSService(database db.Database, configCache *ConfigCache, notifier CSNotifier) *CSService {
	return &CSService{db: database, configCache: configCache, notifier: notifier, clock: RealClock{}, httpClient: &http.Client{}}
}

// LastResult returns the latest sync summary.
func (s *CSService) LastResult() CSSyncResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastResult
}

func (s *CSService) settings() *CustomerSuccessSettings {
	return LoadCustomerSuccessSettings(s.configCache.Get)
}

// SyncOnce runs one full cycle: orgs (hourly), tickets, scoring, alerts, digest.
func (s *CSService) SyncOnce(ctx context.Context) (res CSSyncResult) {
	now := s.clock.Now()
	res.At = now
	defer func() {
		s.mu.Lock()
		s.lastResult = res
		s.mu.Unlock()
		_ = s.configCache.Set(cfgCSLastSync, now.UTC().Format(time.RFC3339))
	}()

	cfg := s.settings()
	zc, err := NewZendeskClientWithConfig(s.configCache, s.httpClient)
	if err != nil {
		res.Err = err.Error()
		return res
	}

	if now.Sub(s.lastOrgSyncTime()) >= csOrgSyncInterval || models.CountCSOrgs(ctx, s.db) == 0 {
		n, err := s.syncOrganizations(ctx, zc, cfg)
		if err != nil {
			res.Err = err.Error()
			return res
		}
		res.Orgs = n
		s.setLastOrgSync(now)
	}

	seen, newTickets, backfill, err := s.syncTickets(ctx, zc, cfg, now)
	res.TicketsSeen, res.Backfilling = seen, backfill
	if err != nil {
		res.Err = err.Error()
		return res
	}

	accounts, err := s.ScoreAccounts(ctx, cfg, now)
	if err != nil {
		res.Err = err.Error()
		return res
	}
	res.AccountsRated = len(accounts)

	if !backfill {
		res.AlertsSent += s.alertNewTickets(ctx, cfg, accounts, newTickets)
	}
	res.AlertsSent += s.alertAccountChanges(ctx, cfg, accounts, now)
	res.AlertsSent += s.maybeSendDigests(ctx, cfg, accounts, now)

	_ = models.PruneTicketFacts(ctx, s.db, now.AddDate(0, 0, -cfg.HistoryDays-30))
	return res
}

func (s *CSService) lastOrgSyncTime() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastOrgSync.IsZero() {
		if v, _ := s.configCache.Get(cfgCSLastOrgSync); v != "" {
			s.lastOrgSync, _ = time.Parse(time.RFC3339, v)
		}
	}
	return s.lastOrgSync
}

func (s *CSService) setLastOrgSync(t time.Time) {
	s.mu.Lock()
	s.lastOrgSync = t
	s.mu.Unlock()
	_ = s.configCache.Set(cfgCSLastOrgSync, t.UTC().Format(time.RFC3339))
}

func (s *CSService) syncOrganizations(ctx context.Context, zc *ZendeskClient, cfg *CustomerSuccessSettings) (int, error) {
	total := 0
	err := zc.EachOrganization(ctx, func(page []ZOrganization) error {
		rows := make([]models.CSOrg, 0, len(page))
		for _, o := range page {
			rows = append(rows, models.CSOrg{
				OrgID:            o.ID,
				Name:             o.Name,
				Tags:             strings.Join(o.Tags, " "),
				RenewalDate:      o.FieldString(cfg.RenewalDateField),
				ContractValue:    o.FieldNumber(cfg.ContractValueField),
				Tier:             o.FieldString(cfg.TierField),
				OwnerRef:         o.FieldString(cfg.OwnerField),
				ZendeskUpdatedAt: o.UpdatedAt,
			})
		}
		total += len(rows)
		return models.UpsertCSOrgs(ctx, s.db, rows)
	})
	return total, err
}

// syncTickets pulls the incremental ticket export from the saved cursor.
func (s *CSService) syncTickets(ctx context.Context, zc *ZendeskClient, cfg *CustomerSuccessSettings, now time.Time) (int, []models.TicketFact, bool, error) {
	cursor, _ := s.configCache.Get(cfgCSTicketCursor)
	backfill := cursor == ""
	start := now.AddDate(0, 0, -cfg.HistoryDays)

	var seen int
	var created []models.TicketFact
	for page := 0; page < csMaxPagesPerRun; page++ {
		p, err := zc.IncrementalTickets(ctx, cursor, start)
		if err != nil {
			return seen, created, backfill, err
		}
		facts := make([]models.TicketFact, 0, len(p.Tickets))
		for i := range p.Tickets {
			t := &p.Tickets[i]
			f := models.TicketFact{
				TicketID: t.ID, Status: t.Status, Priority: t.Priority, Tags: t.Tags,
				CSAT: t.SatisfactionRating.Score, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
			}
			if t.OrganizationID != nil {
				f.OrgID = *t.OrganizationID
			}
			facts = append(facts, f)
		}
		isNew, err := models.UpsertTicketFacts(ctx, s.db, facts)
		if err != nil {
			return seen, created, backfill, err
		}
		for i := range facts {
			f := &facts[i]
			if isNew[f.TicketID] {
				created = append(created, *f)
			}
		}
		seen += len(facts)
		if p.AfterCursor != "" {
			cursor = p.AfterCursor
			if err := s.configCache.Set(cfgCSTicketCursor, cursor); err != nil {
				return seen, created, backfill, err
			}
		}
		if p.EndOfStream || p.AfterCursor == "" {
			break
		}
	}
	return seen, created, backfill, nil
}

// ScoredAccount pairs an account with its computed health.
type ScoredAccount struct {
	models.CSAccountRow
	Activity *models.OrgActivity
	Health   HealthResult
	Owner    *models.User
}

// ScoreAccounts scores every synced account and stores today's snapshot.
func (s *CSService) ScoreAccounts(ctx context.Context, cfg *CustomerSuccessSettings, now time.Time) ([]ScoredAccount, error) {
	scored, err := BuildScoredAccounts(ctx, s.db, cfg, now)
	if err != nil {
		return nil, err
	}
	snaps := make([]models.HealthSnapshot, len(scored))
	for i := range scored {
		snaps[i] = models.HealthSnapshot{OrgID: scored[i].OrgID, Score: scored[i].Health.Score, Band: scored[i].Health.Band}
	}
	if err := models.SaveHealthSnapshots(ctx, s.db, now.UTC(), snaps); err != nil {
		return nil, err
	}
	return scored, nil
}

// BuildScoredAccounts computes health for all accounts without saving.
func BuildScoredAccounts(ctx context.Context, database db.Database, cfg *CustomerSuccessSettings, now time.Time) ([]ScoredAccount, error) {
	rows, err := models.ListCSAccounts(ctx, database)
	if err != nil {
		return nil, err
	}
	activity, err := models.GetOrgActivity(ctx, database, now, cfg.EscalationTags)
	if err != nil {
		return nil, err
	}
	users, _ := models.GetAllUsers(database)

	out := make([]ScoredAccount, 0, len(rows))
	for i := range rows {
		out = append(out, scoreAccountRow(&rows[i], activity[rows[i].OrgID], users, cfg, now))
	}
	return out, nil
}

// BuildScoredAccount computes health for one account. The account page used
// to score every account to show one.
func BuildScoredAccount(ctx context.Context, database db.Database, cfg *CustomerSuccessSettings, now time.Time, orgID int64) (*ScoredAccount, error) {
	row, err := models.GetCSAccount(ctx, database, orgID)
	if err != nil {
		return nil, err
	}
	act, err := models.GetOrgActivityFor(ctx, database, now, cfg.EscalationTags, orgID)
	if err != nil {
		return nil, err
	}
	users, _ := models.GetAllUsers(database)
	a := scoreAccountRow(row, act, users, cfg, now)
	return &a, nil
}

func scoreAccountRow(r *models.CSAccountRow, act *models.OrgActivity, users []models.User, cfg *CustomerSuccessSettings, now time.Time) ScoredAccount {
	if act == nil {
		act = &models.OrgActivity{OrgID: r.OrgID}
	}
	in := AccountActivity{
		OpenTickets: act.OpenTickets, UrgentOpen: act.UrgentOpen, EscalatedOpen: act.EscalatedOpen,
		SLABreaches30d: act.SLABreaches30d, GoodCSAT90d: act.GoodCSAT90d, BadCSAT90d: act.BadCSAT90d,
		Tickets30d: act.Tickets30d, Tickets90dBefore: act.Tickets90dBefore,
		HasTicketHistory: act.TotalTickets > 0, RenewalWindowDays: cfg.RenewalWindowDays,
	}
	if act.LastTicketAt.Valid {
		in.LastTicketAt, _ = time.Parse(models.SQLiteTime, act.LastTicketAt.String)
	}
	if rd, ok := ParseRenewalDate(r.RenewalDate); ok {
		in.RenewalDate = rd
	}
	return ScoredAccount{
		CSAccountRow: *r,
		Activity:     act,
		Health:       ScoreAccount(&in, &cfg.Weights, cfg.SilenceDays, now),
		Owner:        resolveOwner(r, users),
	}
}

// resolveOwner prefers a TicketPulse-assigned owner, then the mapped Zendesk
// field (matched by email, then by name).
func resolveOwner(r *models.CSAccountRow, users []models.User) *models.User {
	if r.OwnerUserID.Valid {
		for i := range users {
			if int64(users[i].ID) == r.OwnerUserID.Int64 {
				return &users[i]
			}
		}
	}
	ref := strings.TrimSpace(strings.ToLower(r.OwnerRef))
	if ref == "" {
		return nil
	}
	for i := range users {
		if strings.EqualFold(users[i].Email, ref) {
			return &users[i]
		}
	}
	for i := range users {
		if strings.EqualFold(users[i].Name, ref) {
			return &users[i]
		}
	}
	return nil
}

func (s *CSService) post(channel string, blocks ...slack.Block) bool {
	if s.notifier == nil || channel == "" {
		return false
	}
	if err := s.notifier.PostBlockMessage(channel, blocks...); err != nil {
		log.Printf("Customer Success alert to %s failed: %v", channel, err)
		return false
	}
	return true
}

func accountChannel(a *ScoredAccount, cfg *CustomerSuccessSettings) string {
	if a.WatchChannelID != "" {
		return a.WatchChannelID
	}
	return cfg.AlertChannelID
}

// alertNewTickets notifies watched accounts' channels about new tickets.
func (s *CSService) alertNewTickets(ctx context.Context, cfg *CustomerSuccessSettings, accounts []ScoredAccount, created []models.TicketFact) int {
	byOrg := map[int64]ScoredAccount{}
	for i := range accounts {
		a := &accounts[i]
		if a.Watched {
			byOrg[a.OrgID] = *a
		}
	}
	sub := s.subdomain()
	sent := 0
	for i := range created {
		t := &created[i]
		a, ok := byOrg[t.OrgID]
		if !ok || s.clock.Now().Sub(t.CreatedAt) > 2*time.Hour {
			continue
		}
		if fresh, _ := models.TryRecordCSAlert(ctx, s.db, a.OrgID, CSAlertNewTicket, strconv.FormatInt(t.TicketID, 10)); !fresh {
			continue
		}
		text := fmt.Sprintf(":eyes: New ticket from watched account *%s*: <%s|#%d> (%s priority). Health %d/100 (%s).",
			a.Name, fmt.Sprintf("https://%s.zendesk.com/agent/tickets/%d", sub, t.TicketID), t.TicketID,
			orDefault(t.Priority, "normal"), a.Health.Score, BandLabel(a.Health.Band))
		if s.post(accountChannel(&a, cfg), csSection(text), csAccountContext(&a)) {
			sent++
		}
	}
	return sent
}

// alertAccountChanges handles health drops, silence and renewal windows.
func (s *CSService) alertAccountChanges(ctx context.Context, cfg *CustomerSuccessSettings, accounts []ScoredAccount, now time.Time) int {
	sent := 0
	weekAgo, err := models.GetScoresOn(ctx, s.db, now.AddDate(0, 0, -7))
	if err != nil {
		log.Printf("Customer Success: loading last week's scores: %v", err)
	}
	for i := range accounts {
		a := &accounts[i]
		channel := accountChannel(a, cfg)
		relevant := a.Watched || a.Health.InRenewal

		if relevant && channel != "" {
			if prev, ok := weekAgo[a.OrgID]; ok && prev-a.Health.Score >= cfg.HealthDropThreshold {
				ref := now.UTC().Format("2006-01-02")
				if fresh, _ := models.TryRecordCSAlert(ctx, s.db, a.OrgID, CSAlertHealthDrop, ref); fresh {
					text := fmt.Sprintf(":chart_with_downwards_trend: *%s* health dropped from %d to %d this week.%s",
						a.Name, prev, a.Health.Score, topSignals(&a.Health, 3))
					if s.post(channel, csSection(text), csAccountContext(a)) {
						sent++
					}
				}
			}
		}

		if a.Watched && a.Health.SilenceFlagged && channel != "" {
			ref := strconv.Itoa(a.Health.DaysSinceLast / cfg.SilenceDays) // once per silence period
			if fresh, _ := models.TryRecordCSAlert(ctx, s.db, a.OrgID, CSAlertSilence, ref); fresh {
				text := fmt.Sprintf(":zipper_mouth_face: *%s* has gone quiet: no tickets in %d days.", a.Name, a.Health.DaysSinceLast)
				if s.post(channel, csSection(text), csAccountContext(a)) {
					sent++
				}
			}
		}

		if cfg.AlertOnRenewal && a.Health.InRenewal {
			if fresh, _ := models.TryRecordCSAlert(ctx, s.db, a.OrgID, CSAlertRenewal, a.RenewalDate); fresh {
				text := fmt.Sprintf(":calendar: *%s* renews in %d days (%s). Health %d/100 (%s).%s",
					a.Name, a.Health.DaysToRenewal, a.RenewalDate, a.Health.Score, BandLabel(a.Health.Band), topSignals(&a.Health, 3))
				posted := s.post(channel, csSection(text), csAccountContext(a))
				if a.Owner != nil && a.Owner.SlackUserID.Valid && a.Owner.SlackUserID.String != channel {
					posted = s.post(a.Owner.SlackUserID.String, csSection(text), csAccountContext(a)) || posted
				}
				if posted {
					sent++
				}
			}
		}
	}
	return sent
}

// maybeSendDigests sends each account owner a weekly DM at the configured time.
func (s *CSService) maybeSendDigests(ctx context.Context, cfg *CustomerSuccessSettings, accounts []ScoredAccount, now time.Time) int {
	if !cfg.DigestEnabled || s.notifier == nil {
		return 0
	}
	loc, err := time.LoadLocation(cfg.DigestTZ)
	if err != nil {
		loc = time.UTC
	}
	local := now.In(loc)
	if !strings.EqualFold(local.Weekday().String(), cfg.DigestWeekday) {
		return 0
	}
	at, err := time.ParseInLocation("15:04", cfg.DigestTime, loc)
	if err != nil {
		return 0
	}
	due := time.Date(local.Year(), local.Month(), local.Day(), at.Hour(), at.Minute(), 0, 0, loc)
	if local.Before(due) || local.Sub(due) > 6*time.Hour {
		return 0
	}

	byOwner := map[int][]ScoredAccount{}
	owners := map[int]*models.User{}
	for i := range accounts {
		a := &accounts[i]
		if a.Owner != nil {
			byOwner[a.Owner.ID] = append(byOwner[a.Owner.ID], *a)
			owners[a.Owner.ID] = a.Owner
		}
	}
	sent := 0
	for id, list := range byOwner {
		u := owners[id]
		if !u.SlackUserID.Valid || u.SlackUserID.String == "" {
			continue
		}
		ref := fmt.Sprintf("%d:%s", id, local.Format("2006-01-02"))
		if fresh, _ := models.TryRecordCSAlert(ctx, s.db, 0, CSAlertDigest, ref); !fresh {
			continue
		}
		if s.post(u.SlackUserID.String, BuildDigestBlocks(ctx, s.db, u, list, now)...) {
			sent++
		}
	}
	return sent
}

// BuildDigestBlocks renders an owner's weekly account digest.
func BuildDigestBlocks(ctx context.Context, database db.Database, owner *models.User, accounts []ScoredAccount, now time.Time) []slack.Block {
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].Health.Score < accounts[j].Health.Score })
	var atRisk, watch, renewing int
	for i := range accounts {
		a := &accounts[i]
		switch a.Health.Band {
		case BandAtRisk:
			atRisk++
		case BandWatch:
			watch++
		}
		if a.Health.InRenewal {
			renewing++
		}
	}
	blocks := []slack.Block{
		slack.NewHeaderBlock(slack.NewTextBlockObject("plain_text", "Your accounts this week", false, false)),
		csSection(fmt.Sprintf("You own *%d* accounts: *%d* at risk, *%d* to watch, *%d* in their renewal window.",
			len(accounts), atRisk, watch, renewing)),
		slack.NewDividerBlock(),
	}
	weekAgo, _ := models.GetScoresOn(ctx, database, now.AddDate(0, 0, -7))
	shown := 0
	for i := range accounts {
		a := &accounts[i]
		if shown >= 10 {
			break
		}
		if a.Health.Band == BandHealthy && !a.Health.InRenewal {
			continue
		}
		change := ""
		if prev, ok := weekAgo[a.OrgID]; ok && prev != a.Health.Score {
			change = fmt.Sprintf(" (%+d this week)", a.Health.Score-prev)
		}
		line := fmt.Sprintf("*<%s|%s>*: %d/100 %s%s", accountURL(a.OrgID), a.Name, a.Health.Score, BandLabel(a.Health.Band), change)
		if a.Health.InRenewal {
			line += fmt.Sprintf(" · renews in %d days", a.Health.DaysToRenewal)
		}
		line += topSignals(&a.Health, 2)
		blocks = append(blocks, csSection(line))
		shown++
	}
	if shown == 0 {
		blocks = append(blocks, csSection(":white_check_mark: All of your accounts are healthy and none are in their renewal window."))
	}
	return blocks
}

// BandLabel is the display name of a health band.
func BandLabel(b string) string {
	switch b {
	case BandHealthy:
		return "Healthy"
	case BandWatch:
		return "Watch"
	case BandAtRisk:
		return "At risk"
	}
	return "Unscored"
}

func topSignals(h *HealthResult, n int) string {
	var neg []HealthSignal
	for _, sig := range h.Signals {
		if sig.Points < 0 {
			neg = append(neg, sig)
		}
	}
	sort.Slice(neg, func(i, j int) bool { return neg[i].Points < neg[j].Points })
	if len(neg) == 0 {
		return ""
	}
	if len(neg) > n {
		neg = neg[:n]
	}
	parts := make([]string, len(neg))
	for i, sig := range neg {
		parts[i] = fmt.Sprintf("%s (%s)", sig.Label, sig.Detail)
	}
	return "\n> " + strings.Join(parts, " · ")
}

func csSection(text string) slack.Block {
	return slack.NewSectionBlock(slack.NewTextBlockObject("mrkdwn", text, false, false), nil, nil)
}

func csAccountContext(a *ScoredAccount) slack.Block {
	parts := []string{fmt.Sprintf("<%s|Open in TicketPulse>", accountURL(a.OrgID))}
	if a.Tier != "" {
		parts = append(parts, "Tier: "+a.Tier)
	}
	if a.ContractValue > 0 {
		parts = append(parts, "Value: "+formatMoney(a.ContractValue))
	}
	if a.Owner != nil {
		parts = append(parts, "Owner: "+a.Owner.Name)
	}
	return slack.NewContextBlock("", slack.NewTextBlockObject("mrkdwn", strings.Join(parts, " · "), false, false))
}

func accountURL(orgID int64) string {
	base := strings.TrimRight(os.Getenv("BASE_URL"), "/")
	if base == "" {
		base = "http://localhost:8080"
	}
	return fmt.Sprintf("%s/accounts/%d", base, orgID)
}

func (s *CSService) subdomain() string {
	return LoadZendeskSettings(s.configCache.Get).Subdomain
}

func formatMoney(v float64) string {
	str := strconv.FormatInt(int64(v+0.5), 10)
	var out []byte
	for i, c := range []byte(str) {
		if i > 0 && (len(str)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	return "$" + string(out)
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// ResetTicketSync forgets the ticket cursor so the next sync re-reads history.
func (s *CSService) ResetTicketSync() error {
	return s.configCache.Set(cfgCSTicketCursor, "")
}
