# Data TicketPulse stores

TicketPulse keeps the minimum it needs and reads everything else live from Zendesk.

| Stored | Contents | Kept for |
| --- | --- | --- |
| Users | Name, email, role, linked Slack user ID, daily summary preferences | Until removed |
| Settings | Configuration values; secrets encrypted with `SESSION_KEY` | Until changed |
| Alert rules | Tag, conditions, channel, alert type | Until deleted |
| Alert log | Ticket ID, tag, alert type, time | Indefinitely |
| Acknowledgment log | Ticket ID, Slack user name and ID, time | 30 days |
| Skipped alerts | Ticket ID, rule, reason, time | 30 days |
| SLA alert cache | Ticket ID, metric, tier already alerted | Until the SLA resolves |
| Customer Success: organizations | Name, tags, and only the mapped fields (renewal date, contract value, tier, owner) | Refreshed hourly |
| Customer Success: ticket metadata | Ticket ID, organization ID, status, priority, tags, CSAT score, created and updated times | History window (default 180 days) plus 30 days |
| Customer Success: health history | One score per account per day | Indefinitely |

## Never stored

- Ticket subjects, descriptions, or comments. The SLA board and account pages read them live and keep them in memory only.
- Requester names, emails, or phone numbers.
- Zendesk users' tokens from Sign in with Zendesk. They're used once to read who signed in, then discarded.

## What TicketPulse writes outside itself

- **Zendesk:** only when someone presses **Acknowledge** in Slack: assigns the ticket and adds an internal note.
- **Slack:** messages to the channels and people you configure.
