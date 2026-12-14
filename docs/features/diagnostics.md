# Diagnostics

**Admin > Diagnostics** shows whether TicketPulse is healthy and explains what it did and didn't do.

| Panel | Shows |
| --- | --- |
| Zendesk polling | Last poll, last success, duration, tickets processed, and the last error |
| Zendesk authentication | OAuth or legacy token, current token's issue and expiry times, scope, and whether Sign in with Zendesk is available |
| Slack and SLA tiers | Socket Mode connection and the active SLA thresholds |
| Alerts sent | Alerts by type over the last 7 days |
| Why alerts were skipped | Skip reasons over the last 7 days, in plain words |
| Skipped alerts | Every skipped alert, filterable by reason and ticket |
| Acknowledgments | Recent acknowledgments with time to acknowledge, and per-person counts and averages over 30 days |

For verbose logs, set `DEBUG_AREAS` (for example `zendesk,sla` or `all`); see [Configuration](../reference/configuration.md).
