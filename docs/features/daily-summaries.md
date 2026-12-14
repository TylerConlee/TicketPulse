# Daily summaries

## Personal daily summary

Each person can get a Slack DM every work day summarizing their queue. Set it up on **Profile**:

| Setting | What it does |
| --- | --- |
| Daily summary | Turns the DM on or off |
| Summary time and timezone | When the DM arrives |
| Work days, work day start and end | Defines "since the end of your previous work day" |
| Tag filter | Limits the summary to tickets with the tags you choose |
| Ticket filter | All tickets, or only tickets assigned to you |

The summary covers the time since the end of the most recent completed work day (days off are skipped, so Monday's summary covers the weekend). It lists:

- **Waiting on your reply:** updated, unsolved tickets where the customer wrote the latest public comment (up to 50 tickets are checked).
- **Active SLAs:** updated tickets with an active SLA, and how long until each breaches.
- **Satisfaction ratings:** good and bad ratings received on the person's tickets.

Each list shows up to 15 tickets. The DM is sent on work days only, at the summary time or as soon after it as TicketPulse can (up to 6 hours late, for example after a restart). A failed send is retried every 15 minutes. It needs the person's Slack account linked on their profile.

## Daily alert log (admins)

An admin can post a daily roll-up of alert activity to one channel under **Admin > Configuration > Daily Alert Log**: alerts sent by type, channel, and tag, the most-alerted tickets, skipped alerts by reason, and acknowledgment rate and average time to acknowledge. "Yesterday" is the previous calendar day in the display timezone set under **Admin > Configuration > General Settings**.
