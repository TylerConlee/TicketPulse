# TicketPulse

TicketPulse is a self-hosted companion to Zendesk and Slack for support and customer success teams. It watches your Zendesk account, tells the right people in Slack when something needs attention, and gives you a live picture of SLA risk and customer health in a web UI.

It works with any Zendesk account. Everything specific to your company, such as which tags matter, which organization fields hold renewal dates, and how SLA warnings are tiered, is configured in the web UI. Nothing about your setup is hardcoded.

## What problems it solves

| Problem | What TicketPulse does |
| --- | --- |
| SLA breaches are noticed too late | Warns in Slack as tickets approach each SLA threshold you set, and when they breach. A live SLA board shows every open ticket's countdown. |
| Important tickets get lost in the queue | Alert rules post to Slack channels when tickets match a tag and/or conditions (organization, priority, status, group, custom field). |
| Nobody knows who picked an alert up | An **Acknowledge** button in Slack assigns the ticket and logs who responded and how fast. |
| Account risk is invisible until a renewal | Scores each Zendesk organization's health from its tickets, escalations, SLA breaches and CSAT, flags renewals, and alerts on watched accounts. |
| Agents start the day without context | Optional daily summaries in Slack DMs: tickets waiting on your reply, open tickets with active SLAs, new CSAT ratings. |

## How it works

```mermaid
flowchart LR
  Z[Zendesk API] -- OAuth, read --> T[TicketPulse]
  T -- alerts, digests --> S[Slack]
  S -- Acknowledge button --> T
  T -- assign + internal note --> Z
  U[Your team] -- browser --> T
```

- TicketPulse polls Zendesk every 5 minutes using an OAuth client you create. It reads tickets, organizations, users, tags, SLA policies, and CSAT.
- It sends alerts and digests through a Slack app you create, connected over Socket Mode, so Slack never needs to reach your server.
- It runs as a single container with a SQLite database. Back up one file and you've backed up everything.

## What it reads, stores, and writes

- **Reads from Zendesk:** tickets, ticket fields, organizations and their custom fields, users, groups, tags, SLA status, and CSAT ratings.
- **Stores:** your settings and rules, alert and acknowledgment logs, and, if Customer Success is on, ticket *metadata* (status, priority, tags, CSAT score, timestamps) and the organization fields you map. It does not store ticket subjects, comments, or requester contact details. Those are read live when a page needs them. See [Data TicketPulse stores](reference/data.md).
- **Writes to Zendesk:** only when someone presses **Acknowledge** in Slack, which assigns the ticket and adds an internal note. It never changes organizations, users, or settings.
- **Writes to Slack:** messages to the channels and people you configure.

## Next steps

1. [Deploy TicketPulse](getting-started/deploy.md)
2. [Connect Zendesk](setup/zendesk.md) and [Slack](setup/slack.md)
3. [Choose how people sign in](setup/sign-in.md)
4. Set up [alert rules](features/alerts.md), [SLA alerts](features/sla.md), and [Customer Success](features/customer-success.md)
