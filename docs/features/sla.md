# SLA alerts and board

TicketPulse reads each open ticket's SLA targets from Zendesk's SLA policies and warns as the time remaining crosses each threshold you set. It doesn't define SLAs itself: set up your policies in Zendesk first (**Admin Center > Objects and rules > Service level agreements**).

## Warning thresholds

An admin sets the thresholds under **Admin > Configuration > SLA alert thresholds**.

| Setting | Default | Notes |
| --- | --- | --- |
| Time remaining | `180, 120, 60, 30, 15` minutes | Up to 7 values, in minutes or durations such as `4h` or `90m`. Each threshold alerts once per ticket and metric. |
| Stop alerting on breaches older than | 24 hours | Avoids a flood of alerts for long-standing breaches, for example right after TicketPulse first starts. |

Each tier gets a color in Slack, with the tightest tier in red. A breach alerts once more, marked **BREACHED**. Only *active* SLA metrics alert; paused or fulfilled ones are skipped.

Changes apply on the next poll, with no restart.

## Live SLA board

**SLA Board** shows every open ticket with an active SLA target, grouped by the same thresholds (Breached, then the tightest tier first), with:

- the account (organization), assignee, and priority
- a live countdown, and whether it's a reply or resolution target
- filters for **Mine**, **Unassigned**, and **Watched accounts**, plus text search

The board refreshes itself after every Zendesk poll. Ticket subjects shown on the board are held in memory only, never written to the database.
