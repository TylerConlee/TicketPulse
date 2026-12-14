# The Integrations page

**Admin > Integrations** lists every tool TicketPulse connects to, with what it does there and whether it's working. Zendesk and Slack are required. Optional tools (HubSpot, Salesforce, Jira, OIDC sign-in) appear as they're added to TicketPulse.

Each card shows:

| Item | What it tells you |
| --- | --- |
| Status | **Connected** when recent calls succeed, **Problem** when the last call or test failed, **No calls yet** right after setup, **Not connected** when credentials haven't been entered |
| Reads and writes / Read only | Whether TicketPulse changes anything in the tool |
| Last successful call, calls since start | Counted from every real API call since TicketPulse last started |
| Last error | The most recent connection problem and when it happened. It stays visible, greyed out, after later calls succeed |
| What TicketPulse does with it | The capabilities it uses, in plain words |
| What it writes | Everything TicketPulse writes to the tool. "Nothing. Read only." for read-only tools |
| Test | Makes a live call with the saved credentials and shows the result, such as which Zendesk user TicketPulse acts as |

## What counts as a problem

Only problems with the connection itself: network failures, rejected or revoked credentials, missing permissions, rate limiting, and server errors. A normal answer such as "ticket not found" or "this person has no Slack account" isn't a problem.

For Slack, the card also shows the **live connection for buttons** (Socket Mode). If it's down, alerts still post, but pressing **Acknowledge** does nothing until it reconnects.

## What each tool writes

| Tool | Writes |
| --- | --- |
| Zendesk | Only when someone presses **Acknowledge** on an alert: assigns the ticket to them and adds an internal note |
| Slack | Alerts, account alerts and the daily alert log in the channels you choose; daily summaries and weekly digests as direct messages |

Credentials are stored encrypted with `SESSION_KEY`.
