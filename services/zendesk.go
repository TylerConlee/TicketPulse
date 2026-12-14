package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/TylerConlee/TicketPulse/logging"
	"github.com/TylerConlee/TicketPulse/middlewares"
	"github.com/TylerConlee/TicketPulse/models"
	"github.com/nukosuke/go-zendesk/zendesk"
)

const (
	AlertTypeNewTicket     = "new_ticket"
	AlertTypeTicketUpdate  = "ticket_update"
	AlertTypeSLABreach     = "sla_deadline" // Deprecated, kept for backward compatibility
	AlertTypeSLAReply      = "sla_reply"
	AlertTypeSLAResolution = "sla_resolution"
)

const (
	MetricTypeReply      = "reply_time"
	MetricTypeResolution = "resolution_time"
)

type ZendeskClient struct {
	client     *zendesk.Client
	httpClient *http.Client
	Subdomain  string
	// BaseURL is the API origin (https://{subdomain}.zendesk.com unless overridden).
	BaseURL string
	// Email and APIToken are only used by the legacy API-token auth mode.
	Email    string
	APIToken string
	DB       db.Database
	Settings ZendeskSettings

	auth            ZendeskAuthenticator
	authInTransport bool

	cacheMu           sync.Mutex
	cacheExpires      time.Time
	requesterCache    map[int64]*User
	organizationCache map[int64]*Organization
}

// lookupCacheTTL bounds how long user and organization lookups are reused.
// Polling builds a fresh client every cycle, but the Slack service keeps one
// for the life of the process, so names and roles must eventually refresh.
const lookupCacheTTL = time.Hour

// expireCachesLocked empties the lookup caches once they are older than
// lookupCacheTTL. The caller holds cacheMu.
func (zc *ZendeskClient) expireCachesLocked() {
	now := time.Now()
	if zc.cacheExpires.IsZero() || now.After(zc.cacheExpires) {
		if !zc.cacheExpires.IsZero() {
			zc.requesterCache = make(map[int64]*User)
			zc.organizationCache = make(map[int64]*Organization)
		}
		zc.cacheExpires = now.Add(lookupCacheTTL)
	}
}

func (zc *ZendeskClient) cacheUser(u *User) {
	if u == nil || u.ID == 0 {
		return
	}
	zc.cacheMu.Lock()
	defer zc.cacheMu.Unlock()
	zc.expireCachesLocked()
	if zc.requesterCache == nil {
		zc.requesterCache = make(map[int64]*User)
	}
	zc.requesterCache[u.ID] = u
}

// SLAPolicyMetric represents SLA metrics for a ticket.
type SLAPolicyMetric struct {
	BreachAt time.Time `json:"breach_at"`
	Stage    string    `json:"stage"`
	Metric   string    `json:"metric"`
	Hours    int       `json:"hours"`
	Minutes  int       `json:"minutes"`
	Days     int       `json:"days"`
}

// SLAInfo holds SLA metrics for a ticket.
type SLAInfo struct {
	PolicyMetrics []SLAPolicyMetric `json:"policy_metrics"`
}

// SatisfactionRating represents CSAT data from Zendesk.
type SatisfactionRating struct {
	ID         int64  `json:"id"`
	Score      string `json:"score"` // good, bad, offered, unoffered
	Comment    string `json:"comment"`
	CreatedAt  string `json:"created_at"`
	TicketID   int64  `json:"ticket_id"`
	AssigneeID int64  `json:"assignee_id"`
}

// User represents a Zendesk user.
type User struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Role  string `json:"role"`
	Email string `json:"email"`
}

// Organization represents a Zendesk organization.
type Organization struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// PollingState tracks the state of Zendesk polling.
type PollingState struct {
	// lastPollTime is when the previous successful poll STARTED its searches.
	// Anything created or updated after it has not been processed yet.
	lastPollTime time.Time
}

// NewPollingState creates a new polling state
func NewPollingState() *PollingState {
	return &PollingState{
		lastPollTime: time.Now().Add(-5 * time.Minute), // Start 5 minutes before now
	}
}

// searchOverlap widens each poll's search window backwards. Zendesk search can
// take a few minutes to index a change, so a ticket updated just before a poll
// may only become searchable after it. Alerts are de-duplicated against the
// alert log, so re-seeing a ticket inside the overlap is harmless.
const searchOverlap = 5 * time.Minute

// maxCatchUp bounds how far back new-ticket and update alerts reach after an
// outage, so a long gap does not flood Slack with day-old alerts.
const maxCatchUp = 24 * time.Hour

// PollWindow is the span a poll is responsible for: changes after Since (the
// previous poll's start) up to Now (this poll's start).
type PollWindow struct {
	Since time.Time
	Now   time.Time
}

// from is the earliest change time this poll alerts on: the previous poll's
// start minus the search overlap, but never more than maxCatchUp ago.
func (w PollWindow) from() time.Time {
	from := w.Since.Add(-searchOverlap)
	if floor := w.Now.Add(-maxCatchUp); from.Before(floor) {
		from = floor
	}
	return from
}

// NewZendeskClient initializes a new ZendeskClient using configuration from the database.
func NewZendeskClient(db db.Database) (*ZendeskClient, error) {
	return NewZendeskClientWithHTTP(db, &http.Client{})
}

// NewZendeskClientWithHTTP initializes a new ZendeskClient with a custom HTTP client.
// This is useful for testing with httptest.Server.
func NewZendeskClientWithHTTP(database db.Database, httpClient *http.Client) (*ZendeskClient, error) {
	settings := LoadZendeskSettings(func(key string) (string, error) {
		return models.GetConfiguration(database, key)
	})
	return NewZendeskClientFromSettings(settings, database, httpClient)
}

// NewZendeskClientWithConfig initializes a ZendeskClient using a ConfigCache instead of direct DB reads.
func NewZendeskClientWithConfig(configCache *ConfigCache, httpClient *http.Client) (*ZendeskClient, error) {
	return NewZendeskClientFromSettings(LoadZendeskSettings(configCache.Get), configCache.db, httpClient)
}

// NewZendeskClientFromSettings builds a client for already-resolved settings.
func NewZendeskClientFromSettings(settings *ZendeskSettings, database db.Database, httpClient *http.Client) (*ZendeskClient, error) {
	if err := settings.Validate(); err != nil {
		return nil, err
	}
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	auth := settings.Authenticator(httpClient)
	authed := newZendeskHTTPClient(httpClient, auth)

	// The go-zendesk library adds no Authorization header when no credential is
	// set; the auth transport supplies it (and refreshes OAuth tokens).
	client, err := zendesk.NewClient(authed)
	if err != nil {
		return nil, fmt.Errorf("failed to create Zendesk client: %v", err)
	}
	if err := client.SetEndpointURL(settings.BaseURL() + "/api/v2"); err != nil {
		return nil, fmt.Errorf("failed to set Zendesk endpoint: %v", err)
	}

	return &ZendeskClient{
		client:            client,
		httpClient:        authed,
		Subdomain:         settings.Subdomain,
		BaseURL:           settings.BaseURL(),
		Email:             settings.Email,
		APIToken:          settings.APIToken,
		DB:                database,
		Settings:          *settings,
		auth:              auth,
		authInTransport:   true,
		requesterCache:    make(map[int64]*User),
		organizationCache: make(map[int64]*Organization),
	}, nil
}

// NewZendeskClientForTesting creates a ZendeskClient for testing without database configuration.
// It accepts legacy credentials directly and uses the provided HTTP client.
func NewZendeskClientForTesting(subdomain, email, apiToken string, httpClient *http.Client) *ZendeskClient {
	return &ZendeskClient{
		client:            nil,
		httpClient:        httpClient,
		Subdomain:         subdomain,
		Email:             email,
		APIToken:          apiToken,
		DB:                nil,
		requesterCache:    make(map[int64]*User),
		organizationCache: make(map[int64]*Organization),
	}
}

// apiURL returns the absolute URL for a Zendesk API path such as "/api/v2/tags".
func (zc *ZendeskClient) apiURL(path string) string {
	base := zc.BaseURL
	if base == "" {
		base = zendeskBaseURL(zc.Subdomain)
	}
	return base + path
}

// do sends an authenticated request to Zendesk.
func (zc *ZendeskClient) do(req *http.Request) (*http.Response, error) {
	if !zc.authInTransport {
		auth := zc.auth
		if auth == nil {
			auth = &APITokenAuth{Email: zc.Email, Token: zc.APIToken}
		}
		if err := auth.Apply(req.Context(), req); err != nil {
			return nil, err
		}
	}
	if zc.httpClient == nil {
		zc.httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	return zc.httpClient.Do(req)
}

// doBuffered sends an authenticated request and returns the response with its
// body read into memory and the connection already released. Use it inside
// pagination loops, where a deferred Body.Close would hold every page's
// connection open until the whole loop finishes.
func (zc *ZendeskClient) doBuffered(req *http.Request) (*http.Response, error) {
	resp, err := zc.do(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

// getJSON performs an authenticated GET and decodes a 200 response into out.
func (zc *ZendeskClient) getJSON(ctx context.Context, url string, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := zc.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("zendesk returned status %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// processTickets sends the alerts due for tickets and returns how many Slack
// sends failed (those alerts were not recorded, so they can be retried).
func processTickets(ctx context.Context, db db.Database, tickets []zendesk.Ticket, slaData map[int64]SLAInfo, sseServer *middlewares.SSEServer, slackService *SlackService, zc *ZendeskClient, window PollWindow) (failed int) {
	userAlerts, err := models.GetAllTagAlerts(db)
	if err != nil {
		log.Printf("Error fetching user alerts: %v", err)
		return 0
	}
	log.Printf("Processing %d tickets...\n", len(tickets))
	logging.Debug(logging.AreaTags, "Loaded %d user tag alert configurations", len(userAlerts))

	tagIndex := buildTagIndex(userAlerts)
	processedTickets := make(map[int64]bool)

	// First pass: match rules, and collect the tickets whose latest comment an
	// update rule needs, so each is looked up once per poll (concurrently).
	matches := make(map[int64][]models.TagAlert, len(tickets))
	var needComments []int64
	for idx := range tickets {
		ticket := &tickets[idx]
		if _, seen := matches[ticket.ID]; seen {
			continue
		}
		matched := matchAlertsForTicket(ticket, tagIndex)
		matches[ticket.ID] = matched
		for i := range matched {
			if matched[i].AlertType == AlertTypeTicketUpdate && isUpdatedTicket(ticket, window.from()) {
				needComments = append(needComments, ticket.ID)
				break
			}
		}
	}
	var comments map[int64]CommentInfo
	if len(needComments) > 0 && zc != nil {
		comments = NewCommentFetcher(zc, 4).FetchBatch(ctx, needComments)
	}

	for idx := range tickets {
		ticket := &tickets[idx]
		if processedTickets[ticket.ID] {
			logging.Debug(logging.AreaPolling, "Ticket #%d: skipping (already processed this cycle)", ticket.ID)
			continue
		}

		matchedAlerts := matches[ticket.ID]
		for i := range matchedAlerts {
			alert := &matchedAlerts[i]
			switch alert.AlertType {
			case AlertTypeNewTicket:
				if !isNewTicket(ticket, window) {
					// Only worth logging for tickets that changed in this window;
					// every open ticket in the SLA list would otherwise be
					// logged as a skipped new-ticket alert on every poll.
					if isUpdatedTicket(ticket, window.from()) {
						recordSkip(ctx, db, alert, ticket, models.SkipReasonNewTicketOutsideWindow)
					}
					continue
				}
				if alreadyAlerted(ctx, db, alert, ticket, AlertTypeNewTicket, time.Time{}) {
					continue // seen again inside the search overlap
				}
				logging.Debug(logging.AreaPolling, "Ticket #%d: new_ticket -> sending alert", ticket.ID)
				if !sendGenericAlert(ctx, db, alert, ticket, slaData, slackService, zc) {
					failed++
				}
			case AlertTypeTicketUpdate:
				skipReason, commentAt := updateAlertDecision(ticket, window, comments)
				switch {
				case skipReason == models.SkipReasonUpdateNotModified:
					// An unchanged ticket from the SLA list: nothing to report.
				case skipReason != "":
					recordSkip(ctx, db, alert, ticket, skipReason)
				case alreadyAlerted(ctx, db, alert, ticket, AlertTypeTicketUpdate, commentAt):
					// This comment was already alerted on (search overlap).
				default:
					if !sendGenericAlert(ctx, db, alert, ticket, slaData, slackService, zc) {
						failed++
					}
				}
			case AlertTypeSLABreach, AlertTypeSLAReply, AlertTypeSLAResolution:
				failed += handleSLAAlerts(ctx, db, alert, ticket, slaData, slackService, zc, window.Now)
			}
		}
		processedTickets[ticket.ID] = true
	}
	middlewares.AddGlobalNotification(sseServer, "Ticket processing complete", fmt.Sprintf("Processed %v tickets...", len(tickets)), "success")
	log.Printf("Ticket processing complete. Processed %d tickets...\n", len(tickets))
	return failed
}

func recordSkip(ctx context.Context, db db.Database, alert *models.TagAlert, ticket *zendesk.Ticket, reason string) {
	if err := models.CreateSkippedAlert(ctx, db, &models.SkippedAlert{
		TicketID:   ticket.ID,
		UserID:     int64(alert.User.ID),
		Tag:        alert.Tag,
		AlertType:  alert.AlertType,
		SkipReason: reason,
	}); err != nil {
		log.Printf("Failed to record skipped alert: %v", err)
	}
}

// alreadyAlerted reports whether this rule (the user's rule on alert.Tag)
// already sent alertType for the ticket at or after `since` (zero = ever).
func alreadyAlerted(ctx context.Context, db db.Database, alert *models.TagAlert, ticket *zendesk.Ticket, alertType string, since time.Time) bool {
	sent, err := models.HasAlertLogSince(ctx, db, int64(alert.User.ID), ticket.ID, alert.Tag, alertType, since)
	if err != nil {
		log.Printf("Alert de-duplication check failed for ticket %d: %v", ticket.ID, err)
		return false
	}
	return sent
}

func buildTagIndex(userAlerts []models.TagAlert) map[string][]models.TagAlert {
	tagIndex := make(map[string][]models.TagAlert)
	for i := range userAlerts {
		alert := &userAlerts[i]
		tagIndex[alert.Tag] = append(tagIndex[alert.Tag], *alert)
		logging.Debug(logging.AreaTags, "  Tag index: tag=%q -> user=%d(%s) alertType=%s channel=%s",
			alert.Tag, alert.User.ID, alert.User.Email, alert.AlertType, alert.SlackChannelID)
	}
	logging.Debug(logging.AreaTags, "Tag index built with %d unique tags", len(tagIndex))
	return tagIndex
}

func matchAlertsForTicket(ticket *zendesk.Ticket, tagIndex map[string][]models.TagAlert) []models.TagAlert {
	var candidates []models.TagAlert
	seenTag := map[string]bool{}
	for _, ticketTag := range ticket.Tags {
		if seenTag[ticketTag] {
			continue
		}
		seenTag[ticketTag] = true
		if alerts, exists := tagIndex[ticketTag]; exists {
			candidates = append(candidates, alerts...)
		}
	}
	candidates = append(candidates, tagIndex[AnyTag]...)

	var matched []models.TagAlert
	for i := range candidates {
		alert := &candidates[i]
		conds := ParseRuleConditions(alert.Conditions)
		if alert.Tag == AnyTag && conds.IsEmpty() {
			continue // never fire on every ticket
		}
		if !conds.Matches(ticket) {
			logging.Debug(logging.AreaTags, "Ticket #%d: rule %d (%s) conditions not met: %s", ticket.ID, alert.ID, alert.Tag, conds.Summary())
			continue
		}
		matched = append(matched, *alert)
	}
	if len(matched) == 0 {
		logging.Debug(logging.AreaTags, "Ticket #%d: no rule matches (ticket tags: %v)", ticket.ID, ticket.Tags)
	} else {
		logging.Debug(logging.AreaTags, "Ticket #%d: matched %d rules via tags %v", ticket.ID, len(matched), ticket.Tags)
	}
	return matched
}

// updateAlertDecision decides whether a ticket_update alert is due. It returns
// an empty skip reason and the comment's time when the latest public comment is
// from the end user and falls inside this poll's window.
func updateAlertDecision(ticket *zendesk.Ticket, window PollWindow, comments map[int64]CommentInfo) (string, time.Time) {
	from := window.from()
	if !isUpdatedTicket(ticket, from) {
		return models.SkipReasonUpdateNotModified, time.Time{}
	}
	info, ok := comments[ticket.ID]
	if !ok || info.Error != nil {
		if ok {
			log.Printf("Skipping update alert for ticket %d: %v", ticket.ID, info.Error)
		}
		return models.SkipReasonUpdateNoEndUserComment, time.Time{}
	}
	if info.IsEndUser && info.LastPublicCommentTime.After(from) {
		logging.Debug(logging.AreaPolling, "Ticket #%d: ticket_update -> sendAlert=true (comment at %s by end-user)",
			ticket.ID, info.LastPublicCommentTime.Format(time.RFC3339))
		return "", info.LastPublicCommentTime
	}
	logging.Debug(logging.AreaPolling, "Ticket #%d: ticket_update -> no new end-user comment", ticket.ID)
	return models.SkipReasonUpdateNoEndUserComment, time.Time{}
}

// sendGenericAlert posts a new-ticket or update alert and records it. It
// returns false if Slack rejected the message.
func sendGenericAlert(ctx context.Context, database db.Database, alert *models.TagAlert, ticket *zendesk.Ticket, slaData map[int64]SLAInfo, slackService *SlackService, zc *ZendeskClient) bool {
	logAlert(alert, ticket, alert.AlertType)
	timestamp := models.DBTime(models.Now())
	alertLog := models.AlertLog{
		UserID:    int64(alert.User.ID),
		TicketID:  int64(ticket.ID),
		Tag:       alert.Tag,
		AlertType: alert.AlertType,
		Timestamp: timestamp,
	}
	slaInfo := slaData[ticket.ID]
	logging.Debug(logging.AreaSlack, "Ticket #%d: sending Slack alert type=%s to channel=%s",
		ticket.ID, alert.AlertType, alert.SlackChannelID)
	if err := slackService.SendSlackMessageWithClient(alert.SlackChannelID, alert.AlertType, "", ticket, &slaInfo, alert.Tag, "#3498DB", zc); err != nil {
		// Not logged as sent, so the next poll tries again.
		log.Printf("Failed to send Slack message for Ticket #%d: %v", ticket.ID, err)
		return false
	}
	// Record only after Slack accepted the message: the log is what
	// de-duplication checks, so recording a failed send would drop the alert.
	if err := models.CreateAlertLog(ctx, database, alertLog); err != nil {
		log.Printf("Failed to record alert log: %v", err)
	}
	return true
}

// handleSLAAlerts sends the SLA alerts due for a ticket and returns how many
// Slack sends failed.
func handleSLAAlerts(ctx context.Context, database db.Database, alert *models.TagAlert, ticket *zendesk.Ticket, slaData map[int64]SLAInfo, slackService *SlackService, zc *ZendeskClient, now time.Time) (failed int) {
	logging.Debug(logging.AreaSLA, "Ticket #%d: processing SLA alert (user alertType=%s, user=%d(%s))",
		ticket.ID, alert.AlertType, alert.User.ID, alert.User.Email)

	slaInfo, ok := slaData[ticket.ID]
	if !ok {
		logging.Debug(logging.AreaSLA, "Ticket #%d: NO SLA data found in slaData map", ticket.ID)
		return
	}

	logging.Debug(logging.AreaSLA, "Ticket #%d: has %d SLA metrics to evaluate", ticket.ID, len(slaInfo.PolicyMetrics))

	for i, metric := range slaInfo.PolicyMetrics {
		label, color, metricType, matches := slaConditionMatchesAt(&metric, now)
		logging.Debug(logging.AreaSLA, "Ticket #%d: metric[%d] %q stage=%q -> matches=%v label=%q metricType=%q",
			ticket.ID, i, metric.Metric, metric.Stage, matches, label, metricType)

		if !matches {
			skipReason := models.SkipReasonSLAStageInactive
			if metric.Stage == "active" {
				skipReason = models.SkipReasonSLAMetricMismatch
			}
			if err := models.CreateSkippedAlert(ctx, database, &models.SkippedAlert{
				TicketID:   int64(ticket.ID),
				UserID:     int64(alert.User.ID),
				Tag:        alert.Tag,
				AlertType:  alert.AlertType,
				SkipReason: skipReason,
				MetricType: metric.Metric,
			}); err != nil {
				log.Printf("Failed to record skipped alert: %v", err)
			}
			continue
		}

		alertType := metricTypeToAlertType(metricType)
		if alertType == "" {
			logging.Debug(logging.AreaSLA, "Ticket #%d: metric[%d] skipped: unknown metricType=%q", ticket.ID, i, metricType)
			continue
		}

		useOldAlertType := (alert.AlertType == AlertTypeSLABreach)
		if !useOldAlertType && alert.AlertType != alertType {
			logging.Debug(logging.AreaSLA, "Ticket #%d: metric[%d] skipped: user wants %q but metric maps to %q",
				ticket.ID, i, alert.AlertType, alertType)
			if err := models.CreateSkippedAlert(ctx, database, &models.SkippedAlert{
				TicketID:   int64(ticket.ID),
				UserID:     int64(alert.User.ID),
				Tag:        alert.Tag,
				AlertType:  alert.AlertType,
				SkipReason: models.SkipReasonSLAMetricMismatch,
				MetricType: metricType,
				Label:      label,
			}); err != nil {
				log.Printf("Failed to record skipped alert: %v", err)
			}
			continue
		}

		if isDuplicateSLAAlert(ctx, database, alert, ticket, alertType, metricType, label, metric.BreachAt) {
			continue
		}

		slaLabel := fmt.Sprintf("%s: %s", metricType, label)
		logAlert(alert, ticket, alertType)
		filteredSLAInfo := SLAInfo{PolicyMetrics: []SLAPolicyMetric{metric}}
		logging.Debug(logging.AreaSlack, "Ticket #%d: sending Slack SLA alert to channel=%s type=%s label=%q",
			ticket.ID, alert.SlackChannelID, alertType, slaLabel)
		if err := slackService.SendSlackMessageWithClient(alert.SlackChannelID, alertType, slaLabel, ticket, &filteredSLAInfo, alert.Tag, color, zc); err != nil {
			// Neither cached nor logged, so the next poll tries again.
			log.Printf("Failed to send Slack message for Ticket #%d: %v", ticket.ID, err)
			failed++
			continue
		}

		cacheSLAAlert(ctx, database, alert, ticket, alertType, metricType, metric.BreachAt, label)
		if err := models.CreateAlertLog(ctx, database, models.AlertLog{
			UserID:    int64(alert.User.ID),
			TicketID:  int64(ticket.ID),
			Tag:       alert.Tag,
			AlertType: alertType,
			Timestamp: models.DBTime(models.Now()),
		}); err != nil {
			log.Printf("Failed to record alert log: %v", err)
		}
	}
	return failed
}

func metricTypeToAlertType(metricType string) string {
	switch metricType {
	case MetricTypeReply:
		return AlertTypeSLAReply
	case MetricTypeResolution:
		return AlertTypeSLAResolution
	default:
		return ""
	}
}

// sameSLACycleTolerance absorbs rounding in breach_at between polls. A larger
// move means a new countdown (for example next_reply_time restarting after the
// customer writes back, or a resolution SLA resuming after a pause).
const sameSLACycleTolerance = time.Minute

// isDuplicateSLAAlert reports whether this rule (the user's rule on alert.Tag)
// already alerted for the same SLA countdown (same breach_at) at the same
// urgency label.
func isDuplicateSLAAlert(ctx context.Context, database db.Database, alert *models.TagAlert, ticket *zendesk.Ticket, alertType, metricType, label string, breachAt time.Time) bool {
	existingAlert, err := models.GetSLAAlertCacheForTag(ctx, database, int(alert.User.ID), int(ticket.ID), alertType, metricType, alert.Tag)
	if err != nil {
		logging.Debug(logging.AreaCache, "Ticket #%d: no cache entry for user=%d type=%s metric=%s -> will alert",
			ticket.ID, alert.User.ID, alertType, metricType)
		return false
	}

	drift := existingAlert.BreachAt.Sub(breachAt)
	if drift < 0 {
		drift = -drift
	}
	sameCycle := breachAt.IsZero() || drift <= sameSLACycleTolerance
	if existingAlert.Label == label && sameCycle {
		logging.Debug(logging.AreaCache, "Ticket #%d: cache hit, same label=%q and breach_at -> SKIPPING (dedup)",
			ticket.ID, label)
		if err := models.CreateSkippedAlert(ctx, database, &models.SkippedAlert{
			TicketID:   int64(ticket.ID),
			UserID:     int64(alert.User.ID),
			Tag:        alert.Tag,
			AlertType:  alertType,
			SkipReason: models.SkipReasonSLADuplicate,
			MetricType: metricType,
			Label:      label,
		}); err != nil {
			log.Printf("Failed to record skipped alert: %v", err)
		}
		return true
	}

	logging.Debug(logging.AreaCache, "Ticket #%d: cache hit, label %q -> %q, breach_at %s -> %s (new cycle=%v), clearing old entry",
		ticket.ID, existingAlert.Label, label, existingAlert.BreachAt.Format(time.RFC3339), breachAt.Format(time.RFC3339), !sameCycle)
	if err := models.ClearSLAAlertCache(ctx, database, existingAlert.ID); err != nil {
		log.Printf("Failed to clear SLA alert cache: %v", err)
	}
	return false
}

func cacheSLAAlert(ctx context.Context, database db.Database, alert *models.TagAlert, ticket *zendesk.Ticket, alertType, metricType string, breachAt time.Time, label string) {
	logEntry := models.SLAAlertCache{
		UserID:     int64(alert.User.ID),
		TicketID:   int64(ticket.ID),
		AlertType:  alertType,
		MetricType: metricType,
		Tag:        alert.Tag,
		BreachAt:   breachAt,
		Label:      label,
	}
	if err := models.CreateSLAAlertCache(ctx, database, &logEntry); err != nil {
		log.Printf("Failed to log SLA alert for Ticket #%d: %v", ticket.ID, err)
	} else {
		logging.Debug(logging.AreaCache, "Ticket #%d: created cache entry for user=%d type=%s metric=%s label=%q",
			ticket.ID, alert.User.ID, alertType, metricType, label)
	}
}

// MaxBreachAge is the default maximum age of a breached SLA before we stop alerting
// on it. The effective value is configurable (see SLAThresholdConfig).
const MaxBreachAge = 24 * time.Hour

// SlaConditionMatches checks if the SLA condition matches the threshold for sending alerts.
// Returns: label, color, metricType, shouldAlert
func SlaConditionMatches(metric *SLAPolicyMetric) (string, string, string, bool) {
	return slaConditionMatchesAt(metric, time.Now())
}

// slaConditionMatchesAt is SlaConditionMatches evaluated at a given time.
func slaConditionMatchesAt(metric *SLAPolicyMetric, now time.Time) (string, string, string, bool) {
	logging.Debug(logging.AreaSLA, "SlaConditionMatches: evaluating metric=%q stage=%q breach_at=%s",
		metric.Metric, metric.Stage, metric.BreachAt.Format(time.RFC3339))

	if metric.Stage != "active" {
		logging.Debug(logging.AreaSLA, "SlaConditionMatches: REJECTED - stage=%q is not active", metric.Stage)
		return "", "", "", false
	}

	// Determine metric type from the metric name.
	// Zendesk SLA metric names:
	//   Reply:      reply_time, first_reply_time, next_reply_time
	//   Resolution: resolution_time, full_resolution_time, total_resolution_time
	metricType := ""
	switch metric.Metric {
	case "reply_time", "first_reply_time", "next_reply_time":
		metricType = MetricTypeReply
	case "resolution_time", "full_resolution_time", "total_resolution_time":
		metricType = MetricTypeResolution
	default:
		logging.Debug(logging.AreaSLA, "SlaConditionMatches: REJECTED - unknown metric name %q", metric.Metric)
		return "", "", "", false
	}

	timeRemaining := metric.BreachAt.Sub(now)
	logging.Debug(logging.AreaSLA, "SlaConditionMatches: metricType=%s timeRemaining=%s", metricType, timeRemaining.Round(time.Second))

	thresholds := ActiveSLAThresholds()
	if timeRemaining < 0 {
		timeSinceBreach := -timeRemaining
		if timeSinceBreach > thresholds.MaxBreachAge {
			logging.Debug(logging.AreaSLA, "SlaConditionMatches: REJECTED - breached %s ago, exceeds MaxBreachAge=%s",
				timeSinceBreach.Round(time.Second), thresholds.MaxBreachAge)
			return "", "", "", false
		}
		logging.Debug(logging.AreaSLA, "SlaConditionMatches: MATCHED - BREACHED %s ago (within MaxBreachAge)", timeSinceBreach.Round(time.Second))
		return "BREACHED", "#FF0000", metricType, true
	}
	if tier, ok := thresholds.Match(timeRemaining); ok {
		logging.Debug(logging.AreaSLA, "SlaConditionMatches: MATCHED - %s (%s)", tier.Label, timeRemaining.Round(time.Second))
		return tier.Label, tier.Color, metricType, true
	}
	logging.Debug(logging.AreaSLA, "SlaConditionMatches: REJECTED - %s remaining, outside all alert thresholds", timeRemaining.Round(time.Second))
	return "", "", "", false
}

// isNewTicket reports whether a ticket was created inside this poll's window
// (since the previous poll started, widened by the search overlap). A fixed
// "last 5 minutes" check missed tickets created just after a poll, because
// polls are 5 minutes apart plus however long each poll takes.
func isNewTicket(ticket *zendesk.Ticket, window PollWindow) bool {
	return ticket.CreatedAt != nil && ticket.CreatedAt.After(window.from())
}

// isUpdatedTicket reports whether a ticket changed after the given time.
func isUpdatedTicket(ticket *zendesk.Ticket, since time.Time) bool {
	return ticket.UpdatedAt != nil && ticket.UpdatedAt.After(since)
}

// Log the alert.
func logAlert(alert *models.TagAlert, ticket *zendesk.Ticket, alertType string) {
	log.Printf("ALERT: [%s] Ticket #%d (Title: '%s') triggered an alert for tag '%s'\n",
		alertType, ticket.ID, ticket.Subject, alert.Tag)
}

// GetRequesterByID retrieves a user from Zendesk based on their ID.
// Results are cached for the lifetime of the ZendeskClient to avoid redundant API calls
// within a single polling cycle.
func (zc *ZendeskClient) GetRequesterByID(userID int64) (*User, error) {
	zc.cacheMu.Lock()
	zc.expireCachesLocked()
	cached, ok := zc.requesterCache[userID]
	zc.cacheMu.Unlock()
	if ok {
		return cached, nil
	}

	endpoint := zc.apiURL(fmt.Sprintf("/api/v2/users/%d.json", userID))

	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := zc.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("zendesk returned status %s", resp.Status)
	}

	var result struct {
		User User `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	zc.cacheMu.Lock()
	if zc.requesterCache == nil {
		zc.requesterCache = make(map[int64]*User)
	}
	zc.requesterCache[userID] = &result.User
	zc.cacheMu.Unlock()
	return &result.User, nil
}

// GetOrganizationByID retrieves an organization from Zendesk based on its ID.
// Results are cached for the lifetime of the ZendeskClient.
func (zc *ZendeskClient) GetOrganizationByID(organizationID int64) (*Organization, error) {
	zc.cacheMu.Lock()
	zc.expireCachesLocked()
	cachedOrg, ok := zc.organizationCache[organizationID]
	zc.cacheMu.Unlock()
	if ok {
		return cachedOrg, nil
	}

	endpoint := zc.apiURL(fmt.Sprintf("/api/v2/organizations/%d.json", organizationID))

	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := zc.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("zendesk returned status %s", resp.Status)
	}

	var result struct {
		Organization Organization `json:"organization"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	zc.cacheMu.Lock()
	if zc.organizationCache == nil {
		zc.organizationCache = make(map[int64]*Organization)
	}
	zc.organizationCache[organizationID] = &result.Organization
	zc.cacheMu.Unlock()
	return &result.Organization, nil
}

// GetLastPublicCommentTime returns when the most recent PUBLIC comment on a
// ticket was made and whether its author is an end user. Comments are read
// newest first, with authors side-loaded, so this is usually one API call no
// matter how long the ticket's history is. Internal notes are skipped.
func (zc *ZendeskClient) GetLastPublicCommentTime(ctx context.Context, ticketID int64) (time.Time, bool, error) {
	logging.Debug(logging.AreaZendesk, "GetLastPublicCommentTime: fetching comments for ticket=%d", ticketID)
	next := zc.apiURL(fmt.Sprintf("/api/v2/tickets/%d/comments.json?sort_order=desc&per_page=%d&include=users", ticketID, commentPageSize))

	scanned := 0
	for page := 0; next != "" && page < maxCommentPages; page++ {
		var out struct {
			Comments []struct {
				AuthorID  int64     `json:"author_id"`
				Public    *bool     `json:"public"`
				CreatedAt time.Time `json:"created_at"`
			} `json:"comments"`
			Users    []User `json:"users"`
			NextPage string `json:"next_page"`
		}
		if err := zc.getJSON(ctx, next, &out); err != nil {
			return time.Time{}, false, fmt.Errorf("failed to retrieve comments for ticket %d: %w", ticketID, err)
		}
		for i := range out.Users {
			zc.cacheUser(&out.Users[i])
		}
		for _, c := range out.Comments {
			scanned++
			if c.Public == nil || !*c.Public {
				continue
			}
			if c.AuthorID <= 0 {
				// Triggers and other system actions comment as author -1:
				// not the customer, and not a user that can be looked up.
				return c.CreatedAt, false, nil
			}
			author, err := zc.GetRequesterByID(c.AuthorID)
			if err != nil {
				return time.Time{}, false, fmt.Errorf("failed to retrieve author details for ticket %d: %w", ticketID, err)
			}
			isEndUser := author.Role == "end-user"
			logging.Debug(logging.AreaZendesk, "GetLastPublicCommentTime: ticket=%d lastPublicComment at %s by authorID=%d role=%s (scanned %d)",
				ticketID, c.CreatedAt.Format(time.RFC3339), c.AuthorID, author.Role, scanned)
			return c.CreatedAt, isEndUser, nil
		}
		next = out.NextPage
	}

	logging.Debug(logging.AreaZendesk, "GetLastPublicCommentTime: ticket=%d no public comments found (%d scanned)", ticketID, scanned)
	return time.Time{}, false, fmt.Errorf("no public comments found for ticket %d", ticketID)
}

const (
	commentPageSize = 10
	// maxCommentPages stops a ticket with an enormous run of internal notes
	// from costing unbounded API calls.
	maxCommentPages = 5
)

// ListAllTags fetches all tags from the Zendesk account using the Tags API.
// It paginates through all results and returns deduplicated tag names.
func (zc *ZendeskClient) ListAllTags() ([]string, error) {
	var allTags []string
	nextPage := zc.apiURL("/api/v2/tags?page[size]=100")

	for nextPage != "" {
		req, err := http.NewRequest("GET", nextPage, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := zc.doBuffered(req)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch tags: %w", err)
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("zendesk tags API returned status %s", resp.Status)
		}

		var result struct {
			Tags []struct {
				Name  string `json:"name"`
				Count int    `json:"count"`
			} `json:"tags"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return nil, fmt.Errorf("failed to decode tags response: %w", err)
		}

		for _, tag := range result.Tags {
			allTags = append(allTags, tag.Name)
		}

		nextPage = result.Links.Next
	}

	logging.Debug(logging.AreaZendesk, "ListAllTags: fetched %d tags from Zendesk", len(allTags))
	return allTags, nil
}

// GetSLALabel describes a ticket's most urgent active SLA metric relative to
// now, for example "first_reply_time: breaches in 2h 10m".
func GetSLALabel(ticket *zendesk.Ticket, slaData map[int64]SLAInfo, now time.Time) string {
	info, ok := slaData[ticket.ID]
	if !ok {
		return "No SLA"
	}
	var best *SLAPolicyMetric
	for i := range info.PolicyMetrics {
		m := &info.PolicyMetrics[i]
		if m.Stage == "active" && !m.BreachAt.IsZero() && (best == nil || m.BreachAt.Before(best.BreachAt)) {
			best = m
		}
	}
	if best == nil {
		return "No active SLA"
	}
	left := best.BreachAt.Sub(now)
	if left < 0 {
		return fmt.Sprintf("%s: breached %s ago", best.Metric, shortDuration(-left))
	}
	return fmt.Sprintf("%s: breaches in %s", best.Metric, shortDuration(left))
}

func shortDuration(d time.Duration) string {
	d = d.Round(time.Minute)
	h, m := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h >= 48:
		return fmt.Sprintf("%dd", h/24)
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	default:
		return fmt.Sprintf("%dm", m)
	}
}

// AssignTicket assigns a Zendesk ticket to the specified user.
func (zc *ZendeskClient) AssignTicket(ticketID int64, assigneeID int64) error {
	_, err := zc.client.UpdateTicket(context.Background(), ticketID, zendesk.Ticket{
		AssigneeID: assigneeID,
	})
	if err != nil {
		return fmt.Errorf("failed to assign ticket %d to user %d: %w", ticketID, assigneeID, err)
	}
	logging.Debug(logging.AreaZendesk, "AssignTicket: ticket=%d assigned to user=%d", ticketID, assigneeID)
	return nil
}

// AddInternalNote posts an internal (private) note on a Zendesk ticket.
func (zc *ZendeskClient) AddInternalNote(ticketID int64, body string) error {
	comment := zendesk.NewPrivateTicketComment(body, 0)
	_, err := zc.client.CreateTicketComment(context.Background(), ticketID, comment)
	if err != nil {
		return fmt.Errorf("failed to add internal note to ticket %d: %w", ticketID, err)
	}
	logging.Debug(logging.AreaZendesk, "AddInternalNote: added note to ticket=%d", ticketID)
	return nil
}

// ShowManyUsers fetches up to 100 users per request.
func (zc *ZendeskClient) ShowManyUsers(ctx context.Context, ids []int64) map[int64]*User {
	out := map[int64]*User{}
	for start := 0; start < len(ids); start += 100 {
		end := start + 100
		if end > len(ids) {
			end = len(ids)
		}
		var res struct {
			Users []User `json:"users"`
		}
		if err := zc.getJSON(ctx, zc.apiURL("/api/v2/users/show_many.json?ids="+joinIDs(ids[start:end])), &res); err != nil {
			logging.Debug(logging.AreaZendesk, "ShowManyUsers failed: %v", err)
			continue
		}
		for i := range res.Users {
			out[res.Users[i].ID] = &res.Users[i]
		}
	}
	return out
}

// ShowManyOrganizations fetches up to 100 organizations per request.
func (zc *ZendeskClient) ShowManyOrganizations(ctx context.Context, ids []int64) map[int64]*Organization {
	out := map[int64]*Organization{}
	for start := 0; start < len(ids); start += 100 {
		end := start + 100
		if end > len(ids) {
			end = len(ids)
		}
		var res struct {
			Organizations []Organization `json:"organizations"`
		}
		if err := zc.getJSON(ctx, zc.apiURL("/api/v2/organizations/show_many.json?ids="+joinIDs(ids[start:end])), &res); err != nil {
			logging.Debug(logging.AreaZendesk, "ShowManyOrganizations failed: %v", err)
			continue
		}
		for i := range res.Organizations {
			out[res.Organizations[i].ID] = &res.Organizations[i]
		}
	}
	return out
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}
