# Diagnostics

**Admin > Diagnostics** shows whether TicketPulse is healthy and explains what it did and didn't do.

| Panel | Shows |
| --- | --- |
| Version | The TicketPulse version and build date, with a link to the release notes |
| Zendesk polling | Last poll, last success, duration, tickets processed, and the last error |
| Zendesk authentication | OAuth or legacy token, current token's issue and expiry times, scope, and whether Sign in with Zendesk is available |
| Slack and SLA tiers | Socket Mode connection and the active SLA thresholds |
| Alerts sent | Alerts by type over the last 7 days |
| Why alerts were skipped | Skip reasons over the last 7 days, in plain words |
| Skipped alerts | Every skipped alert, filterable by reason and ticket |
| Acknowledgments | Recent acknowledgments with time to acknowledge, and per-person counts and averages over 30 days |
| Background jobs | Every recurring task: whether it's running, OK, failed or switched off, its last error, when it last ran and how long it took, and when it runs next |

## Background jobs

TicketPulse's recurring work all runs on one scheduler, and each task is listed under **Background jobs**:

| Job | Runs | What it does |
| --- | --- | --- |
| Zendesk polling | Every 5 minutes | Checks for new and updated tickets and SLA deadlines, and sends alerts |
| Daily summaries | Every minute | Sends each person's daily summary at their chosen time |
| Daily alert log | Every minute | Posts yesterday's alert activity at the configured time |
| Zendesk tag list | Every 6 hours | Refreshes tag suggestions for alert rules |
| Data cleanup | Every 6 hours | Deletes skipped-alert and acknowledgment records older than 30 days |
| Customer Success sync | Every 5 minutes, while Customer Success is on | Syncs accounts, rescores health, sends account alerts and digests |

Each interval counts from the end of the previous run, and a job never runs twice at once. **Run now** queues a job immediately, for example after fixing a Zendesk connection problem, instead of waiting for its next run. A job that fails keeps running on schedule; its last error stays visible until a later run succeeds.

For verbose logs, set `DEBUG_AREAS` (for example `zendesk,sla` or `all`); see [Configuration](../reference/configuration.md).
