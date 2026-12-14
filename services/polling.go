// Package services provides core business logic for TicketPulse.
package services

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/TylerConlee/TicketPulse/middlewares"
	"github.com/TylerConlee/TicketPulse/models"
	"github.com/nukosuke/go-zendesk/zendesk"
	"golang.org/x/sync/errgroup"
)

// PollingService encapsulates the Zendesk polling logic for testability.
type PollingService struct {
	db           db.Database
	sseServer    *middlewares.SSEServer
	slackService *SlackService
	clock        Clock
	pollingState *PollingState
	configCache  *ConfigCache
}

// PollingResult represents the result of a single polling iteration.
type PollingResult struct {
	SLATicketsCount       int
	UpdatedTicketsCount   int
	ProcessedTicketsCount int
	FailedSends           int // Slack alerts that were rejected and will be retried
	Error                 error
}

// NewPollingService creates a new PollingService.
func NewPollingService(db db.Database, sseServer *middlewares.SSEServer, slackService *SlackService, configCache *ConfigCache) *PollingService {
	return &PollingService{
		db:           db,
		sseServer:    sseServer,
		slackService: slackService,
		clock:        RealClock{},
		pollingState: NewPollingState(),
		configCache:  configCache,
	}
}

// NewPollingServiceWithClock creates a new PollingService with a custom clock for testing.
func NewPollingServiceWithClock(db db.Database, sseServer *middlewares.SSEServer, slackService *SlackService, clock Clock, configCache *ConfigCache) *PollingService {
	return &PollingService{
		db:           db,
		sseServer:    sseServer,
		slackService: slackService,
		clock:        clock,
		pollingState: NewPollingStateWithClock(clock),
		configCache:  configCache,
	}
}

// NewPollingStateWithClock creates a new polling state with a custom clock.
func NewPollingStateWithClock(clock Clock) *PollingState {
	return &PollingState{
		lastPollTime: clock.Now().Add(-5 * time.Minute),
	}
}

// PollOnce performs a single polling iteration.
// This is the testable core of the polling logic.
func (ps *PollingService) PollOnce(ctx context.Context) (result PollingResult) {
	started := time.Now()
	// The window this poll covers starts where the previous poll's searches
	// started, and ends now: anything changed while this poll runs is picked up
	// by the next one.
	window := PollWindow{Since: ps.pollingState.lastPollTime, Now: ps.clock.Now()}
	defer func() {
		Health.RecordPoll(started, result.ProcessedTicketsCount, result.Error)
	}()
	if ps.configCache != nil {
		SetActiveSLAThresholds(LoadSLAThresholdConfig(ps.configCache.Get).Resolve())
	}

	var zendeskClient *ZendeskClient
	var err error
	if ps.configCache != nil {
		zendeskClient, err = NewZendeskClientWithConfig(ps.configCache, &http.Client{})
	} else {
		zendeskClient, err = NewZendeskClient(ps.db)
	}
	if err != nil {
		if ps.sseServer != nil {
			middlewares.AddGlobalNotification(ps.sseServer, "Zendesk Configuration Error", fmt.Sprintf("Error fetching Zendesk configuration: %v", err), "danger")
			broadcastStatusUpdates(ps.sseServer, "zendesk", "error", "Error fetching Zendesk configuration")
		}
		result.Error = fmt.Errorf("failed to create Zendesk client: %w", err)
		return result
	}

	if ps.sseServer != nil {
		middlewares.AddGlobalNotification(ps.sseServer, "Refreshing Zendesk tickets", "Requesting tickets from Zendesk", "info")
	}
	log.Println("Requesting tickets from Zendesk...")

	// Fetch SLA tickets and new/updated tickets in parallel
	var slaTickets []zendesk.Ticket
	var slaData map[int64]SLAInfo
	var newUpdatedTickets []zendesk.Ticket

	g, gCtx := errgroup.WithContext(ctx)

	g.Go(func() error {
		var slaErr error
		slaTickets, slaData, slaErr = zendeskClient.SearchTicketsWithActiveSLA(gCtx)
		if slaErr != nil {
			return fmt.Errorf("failed to search SLA tickets: %w", slaErr)
		}
		return nil
	})

	g.Go(func() error {
		var updErr error
		newUpdatedTickets, updErr = zendeskClient.SearchNewOrUpdatedTickets(gCtx, window.from())
		if updErr != nil {
			return fmt.Errorf("failed to search new/updated tickets: %w", updErr)
		}
		return nil
	})

	if err = g.Wait(); err != nil {
		if ps.sseServer != nil {
			middlewares.AddGlobalNotification(ps.sseServer, "Zendesk Connectivity Error", fmt.Sprintf("Error fetching tickets: %v", err), "warning")
			broadcastStatusUpdates(ps.sseServer, "zendesk", "error", "Error fetching tickets")
		}
		result.Error = err
		return result
	}

	setLatestSLAData(slaData, time.Now())
	recordSLABreaches(ctx, ps.db, slaData, window.Now)
	Board.Set(BuildBoard(ctx, ps.db, zendeskClient, slaTickets, slaData, window.Now))
	if ps.sseServer != nil {
		ps.sseServer.NotifyAll(`{"event":"board-update"}`)
	}

	result.SLATicketsCount = len(slaTickets)
	result.UpdatedTicketsCount = len(newUpdatedTickets)
	log.Printf("Fetched %d SLA tickets and %d new/updated tickets", len(slaTickets), len(newUpdatedTickets))

	// Deduplicate tickets by ID (SLA tickets may overlap with new/updated tickets)
	allTickets := deduplicateTickets(slaTickets, newUpdatedTickets)
	if len(allTickets) == 0 {
		log.Println("No tickets to process")
	} else {
		result.FailedSends = processTickets(ctx, ps.db, allTickets, slaData, ps.sseServer, ps.slackService, zendeskClient, window)
		result.ProcessedTicketsCount = len(allTickets)
	}

	// Clear expired SLA cache entries
	if err := models.ClearExpiredSLAAlertCache(ctx, ps.db, ActiveSLAThresholds().MaxBreachAge); err != nil {
		log.Printf("Failed to clear expired SLA cache: %v", err)
	}

	// The next poll covers everything changed since this one started searching.
	// If Slack rejected any alert, keep the window open instead, so the next
	// poll sees those tickets again and retries (alerts that did go out are
	// de-duplicated). After failedSendRetryWindow it moves on regardless, so a
	// channel that keeps failing can't make every poll re-read hours of tickets.
	if result.FailedSends > 0 && window.Now.Sub(window.Since) < failedSendRetryWindow {
		log.Printf("%d Slack alert(s) failed; the next poll will retry them", result.FailedSends)
	} else {
		if result.FailedSends > 0 {
			log.Printf("%d Slack alert(s) failed and are past the %s retry window; giving up on them", result.FailedSends, failedSendRetryWindow)
		}
		ps.pollingState.lastPollTime = window.Now
	}

	return result
}

// StartPolling runs the polling loop. This is the entry point for production use.
// GetLastPollTime returns the last poll time for testing.
func (ps *PollingService) GetLastPollTime() time.Time {
	return ps.pollingState.lastPollTime
}

// SetLastPollTime sets the last poll time for testing.
func (ps *PollingService) SetLastPollTime(t time.Time) {
	ps.pollingState.lastPollTime = t
}

// deduplicateTickets merges multiple ticket slices and removes duplicates by ID,
// keeping the first occurrence.
func deduplicateTickets(slices ...[]zendesk.Ticket) []zendesk.Ticket {
	seen := make(map[int64]bool)
	var result []zendesk.Ticket
	for _, tickets := range slices {
		for i := range tickets {
			t := &tickets[i]
			if !seen[t.ID] {
				seen[t.ID] = true
				result = append(result, *t)
			}
		}
	}
	return result
}

// recordSLABreaches logs breached, still-active SLA metrics for account health.
func recordSLABreaches(ctx context.Context, database db.Database, slaData map[int64]SLAInfo, now time.Time) {
	for ticketID, info := range slaData {
		for _, m := range info.PolicyMetrics {
			if m.Stage == "active" && !m.BreachAt.IsZero() && m.BreachAt.Before(now) {
				if err := models.RecordSLABreach(ctx, database, ticketID, m.Metric, m.BreachAt); err != nil {
					log.Printf("Failed to record SLA breach for ticket %d: %v", ticketID, err)
				}
			}
		}
	}
}

// failedSendRetryWindow is how long alerts that Slack rejected keep being
// retried by re-polling their window.
const failedSendRetryWindow = time.Hour

// slaDataMaxAge is how old the last poll's SLA data may be for a daily summary
// to reuse it instead of running the full SLA search again.
const slaDataMaxAge = 10 * time.Minute

var latestSLA struct {
	sync.RWMutex
	data map[int64]SLAInfo
	at   time.Time
}

func setLatestSLAData(data map[int64]SLAInfo, at time.Time) {
	latestSLA.Lock()
	latestSLA.data, latestSLA.at = data, at
	latestSLA.Unlock()
}

// LatestSLAData returns the most recent poll's SLA data if it is younger than maxAge.
func LatestSLAData(maxAge time.Duration) (map[int64]SLAInfo, bool) {
	latestSLA.RLock()
	defer latestSLA.RUnlock()
	if latestSLA.data == nil || time.Since(latestSLA.at) > maxAge {
		return nil, false
	}
	return latestSLA.data, true
}
