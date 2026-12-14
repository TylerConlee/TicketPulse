package services

import (
	"context"
	"errors"
	"time"

	"github.com/TylerConlee/TicketPulse/jobs"
)

// Job intervals. Every job waits this long after a run finishes.
const (
	zendeskPollEvery = 5 * time.Minute
	minuteJobEvery   = time.Minute
	tagCacheEvery    = 6 * time.Hour
	cleanupEvery     = 6 * time.Hour

	slackChannelsEvery = 30 * time.Minute
)

// RegisterJobs adds the Zendesk polling job.
func (ps *PollingService) RegisterJobs(r *jobs.Runner) {
	r.Register(&jobs.Job{
		Name:        "zendesk-poll",
		Title:       "Zendesk polling",
		Description: "Checks Zendesk for new and updated tickets and SLA deadlines, and sends alerts.",
		Every:       zendeskPollEvery,
		RunAtStart:  true,
		Run: func(ctx context.Context) error {
			return ps.PollOnce(ctx).Error
		},
	})
}

// RegisterJobs adds the scheduled summary, alert log, tag cache and cleanup jobs.
func (s *SchedulerService) RegisterJobs(r *jobs.Runner) {
	r.Register(&jobs.Job{
		Name:        "daily-summaries",
		Title:       "Daily summaries",
		Description: "Sends each person's daily summary DM at their chosen time.",
		Every:       minuteJobEvery,
		Run:         s.checkAndSendSummaries,
	})
	r.Register(&jobs.Job{
		Name:        "daily-alert-log",
		Title:       "Daily alert log",
		Description: "Posts yesterday's alert activity to the configured channel at the configured time.",
		Every:       minuteJobEvery,
		Run:         s.checkAndSendDailyAlertLog,
	})
	r.Register(&jobs.Job{
		Name:        "tag-cache",
		Title:       "Zendesk tag list",
		Description: "Refreshes the tag suggestions used when building alert rules.",
		Every:       tagCacheEvery,
		RunAtStart:  true,
		Run:         func(context.Context) error { return s.refreshTagCache() },
	})
	r.Register(&jobs.Job{
		Name:        "cleanup",
		Title:       "Data cleanup",
		Description: "Deletes skipped-alert and acknowledgment records older than 30 days.",
		Every:       cleanupEvery,
		Run:         s.cleanupOldAlertData,
	})
}

// RegisterJobs adds the Customer Success sync, which runs only while Customer
// Success is switched on.
func (s *CSService) RegisterJobs(r *jobs.Runner) {
	r.Register(&jobs.Job{
		Name:        "cs-sync",
		Title:       "Customer Success sync",
		Description: "Syncs organizations and ticket activity, rescores account health, and sends account alerts and digests.",
		Every:       csSyncInterval,
		RunAtStart:  true,
		Enabled:     func() bool { return s.settings().Enabled },
		Run: func(ctx context.Context) error {
			if res := s.SyncOnce(ctx); res.Err != "" {
				return errors.New(res.Err)
			}
			return nil
		},
	})
}

// RegisterJobs adds the Slack channel-list refresh.
func (s *SlackService) RegisterJobs(r *jobs.Runner) {
	r.Register(&jobs.Job{
		Name:        "slack-channels",
		Title:       "Slack channel list",
		Description: "Refreshes the channels offered when choosing where alerts go.",
		Every:       slackChannelsEvery,
		Run:         s.RefreshChannels,
	})
}

// AnnounceConnected tells open browser pages that Zendesk polling is running.
func (ps *PollingService) AnnounceConnected() {
	if ps.sseServer != nil {
		broadcastStatusUpdates(ps.sseServer, "zendesk", "connected", "")
	}
}
