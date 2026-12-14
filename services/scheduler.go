package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/TylerConlee/TicketPulse/logging"
	"github.com/TylerConlee/TicketPulse/models"
)

// SchedulerService handles scheduled tasks like daily summaries
type SchedulerService struct {
	db           db.Database
	slackService *SlackService
	configCache  *ConfigCache

	attemptsMu   sync.Mutex
	lastAttempts map[int]time.Time
}

// scheduleCatchUp is how long after its time a daily job may still run. The
// old check fired only within one minute of the target, so a slow scheduler
// tick, a restart or one failed attempt meant no summary that day.
const scheduleCatchUp = 6 * time.Hour

// summaryRetryInterval spaces out retries of a failed daily summary.
const summaryRetryInterval = 15 * time.Minute

// scheduleDue reports whether a daily job set for hh:mm in loc is due at now:
// at or after that time today, within scheduleCatchUp. It also returns
// today's date (midnight in loc).
func scheduleDue(now time.Time, loc *time.Location, hh, mm int) (bool, time.Time) {
	local := now.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	at := time.Date(local.Year(), local.Month(), local.Day(), hh, mm, 0, 0, loc)
	return !local.Before(at) && local.Sub(at) < scheduleCatchUp, today
}

func (s *SchedulerService) retryAllowed(userID int, now time.Time) bool {
	s.attemptsMu.Lock()
	defer s.attemptsMu.Unlock()
	last, ok := s.lastAttempts[userID]
	return !ok || now.Sub(last) >= summaryRetryInterval
}

func (s *SchedulerService) noteAttempt(userID int, now time.Time) {
	s.attemptsMu.Lock()
	defer s.attemptsMu.Unlock()
	if s.lastAttempts == nil {
		s.lastAttempts = map[int]time.Time{}
	}
	s.lastAttempts[userID] = now
}

// NewSchedulerService creates a new scheduler service
func NewSchedulerService(db db.Database, slackService *SlackService, configCache *ConfigCache) *SchedulerService {
	return &SchedulerService{
		db:           db,
		slackService: slackService,
		configCache:  configCache,
	}
}

// checkAndSendSummaries checks all users with daily summary enabled and sends summaries if needed
func (s *SchedulerService) checkAndSendSummaries(ctx context.Context) error {
	users, err := models.GetUsersWithDailySummaryEnabled(s.db)
	if err != nil {
		return fmt.Errorf("failed to get users with daily summary enabled: %w", err)
	}

	logging.Debug(logging.AreaScheduler, "checkAndSendSummaries: found %d users with daily summary enabled", len(users))

	now := time.Now()

	// Collect users that need summaries
	type summaryTask struct {
		user  models.User
		today time.Time
	}
	var tasks []summaryTask

	for i := range users {
		user := &users[i]
		if !user.SummaryTime.Valid {
			logging.Debug(logging.AreaScheduler, "User %s: no summary time configured, skipping", user.Email)
			continue
		}

		if !user.WorkDayStartTime.Valid || !user.WorkDayEndTime.Valid || !user.Timezone.Valid {
			log.Printf("User %s has daily summary enabled but missing work day settings, skipping", user.Email)
			continue
		}

		loc, err := time.LoadLocation(user.Timezone.String)
		if err != nil {
			log.Printf("Invalid timezone for user %s: %v", user.Email, err)
			continue
		}

		summaryTime := user.SummaryTime.Time
		due, today := scheduleDue(now, loc, summaryTime.Hour(), summaryTime.Minute())
		if !due {
			continue
		}
		if !workDaySet(user.WorkDays)[today.Weekday()] {
			logging.Debug(logging.AreaScheduler, "User %s: %s is not a work day, skipping", user.Email, today.Weekday())
			continue
		}
		if _, err := models.GetDailySummaryLog(ctx, s.db, user.ID, today); err == nil {
			continue // already sent today
		}
		if !s.retryAllowed(user.ID, now) {
			continue
		}
		tasks = append(tasks, summaryTask{user: *user, today: today})
	}

	if len(tasks) == 0 {
		return nil
	}

	// Send summaries concurrently with bounded parallelism
	const maxConcurrency = 3
	sem := make(chan struct{}, maxConcurrency)
	var wg sync.WaitGroup

	for i := range tasks {
		task := &tasks[i]
		wg.Add(1)
		go func(t summaryTask) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			logging.Debug(logging.AreaScheduler, "User %s: sending daily summary now", t.user.Email)
			s.noteAttempt(t.user.ID, now)
			if err := s.sendDailySummary(ctx, &t.user); err != nil {
				log.Printf("Failed to send daily summary to user %s: %v", t.user.Email, err)
				return
			}

			if err := models.CreateDailySummaryLog(ctx, s.db, t.user.ID, t.today); err != nil {
				log.Printf("Failed to log daily summary for user %s: %v", t.user.Email, err)
			}
			logging.Debug(logging.AreaScheduler, "User %s: daily summary sent and logged successfully", t.user.Email)
		}(*task)
	}

	wg.Wait()
	return nil
}

// sendDailySummary sends a daily summary to a user
func (s *SchedulerService) sendDailySummary(ctx context.Context, user *models.User) error {
	// Create Zendesk client
	zc, err := NewZendeskClient(s.db)
	if err != nil {
		return fmt.Errorf("failed to create Zendesk client: %w", err)
	}

	// Get user's configured tags if tag filter is set to configured_tags
	var userTags []string
	if user.SummaryTagFilter == TagFilterConfiguredTags {
		tagAlerts, err := models.GetTagAlertsByUser(s.db, user.ID)
		if err != nil {
			log.Printf("Failed to get user tags for %s: %v", user.Email, err)
		} else {
			// Extract unique tags
			tagMap := make(map[string]bool)
			for i := range tagAlerts {
				alert := &tagAlerts[i]
				if !tagMap[alert.Tag] {
					tagMap[alert.Tag] = true
					userTags = append(userTags, alert.Tag)
				}
			}
		}
	}

	tagFilterMode := user.SummaryTagFilter
	if tagFilterMode == "" {
		tagFilterMode = TagFilterAllTags
	}
	ticketFilterMode := user.SummaryTicketFilter
	if ticketFilterMode == "" {
		ticketFilterMode = TicketFilterAssigned
	}

	_, err = zc.GenerateDailySummary(ctx, s.slackService, &SummaryOptions{
		UserEmail:        user.Email,
		WorkDayStart:     user.WorkDayStartTime.Time,
		WorkDayEnd:       user.WorkDayEndTime.Time,
		Timezone:         user.Timezone.String,
		WorkDays:         user.WorkDays,
		TagFilterMode:    tagFilterMode,
		TicketFilterMode: ticketFilterMode,
		UserTags:         userTags,
	})
	if err != nil {
		return fmt.Errorf("failed to generate daily summary: %w", err)
	}

	log.Printf("Daily summary sent to user %s", user.Email)
	return nil
}

// checkAndSendDailyAlertLog checks if the daily alert log should be sent.
func (s *SchedulerService) checkAndSendDailyAlertLog(ctx context.Context) error {
	if s.configCache == nil {
		return nil
	}

	enabled, err := s.configCache.Get("daily_alert_log_enabled")
	if err != nil || enabled != "on" {
		return nil
	}

	channelID, err := s.configCache.Get("daily_alert_log_channel_id")
	if err != nil || channelID == "" {
		return nil
	}

	targetTime, err := s.configCache.Get("daily_alert_log_time")
	if err != nil || targetTime == "" {
		return nil
	}

	tz := DisplayTimezoneName(s.configCache.Get)
	loc, err := time.LoadLocation(tz)
	if err != nil {
		log.Printf("Invalid daily alert log timezone %q: %v", tz, err)
		return nil
	}

	parsedTarget, err := time.Parse("15:04", targetTime)
	if err != nil {
		log.Printf("Invalid daily alert log time %q: %v", targetTime, err)
		return nil
	}
	if due, _ := scheduleDue(time.Now(), loc, parsedTarget.Hour(), parsedTarget.Minute()); !due {
		return nil
	}
	// sendDailyAlertLog records each date it posts, so later ticks skip it.
	return sendDailyAlertLog(ctx, s.db, s.slackService, s.configCache)
}

func (s *SchedulerService) cleanupOldAlertData(ctx context.Context) error {
	const retentionDays = 30
	var errs []error
	if err := models.ClearOldSkippedAlerts(ctx, s.db, retentionDays); err != nil {
		errs = append(errs, fmt.Errorf("skipped alerts: %w", err))
	}
	if err := models.ClearOldAcknowledgmentLogs(ctx, s.db, retentionDays); err != nil {
		errs = append(errs, fmt.Errorf("acknowledgment logs: %w", err))
	}
	return errors.Join(errs...)
}

// refreshTagCache fetches all tags from Zendesk and stores them in the cache table.
func (s *SchedulerService) refreshTagCache() error {
	zc, err := NewZendeskClient(s.db)
	if err != nil {
		return fmt.Errorf("connecting to Zendesk: %w", err)
	}

	tags, err := zc.ListAllTags()
	if err != nil {
		return fmt.Errorf("listing tags from Zendesk: %w", err)
	}

	if err := models.ClearAndReplaceCachedTags(s.db, tags); err != nil {
		return fmt.Errorf("storing tags: %w", err)
	}

	log.Printf("Tag cache refresh: cached %d tags from Zendesk", len(tags))
	return nil
}
