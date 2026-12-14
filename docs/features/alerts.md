# Alert rules

An alert rule posts to a Slack channel when a Zendesk ticket matches it. Each person manages their own rules under **Alerts**; admins can see everyone's.

## What a rule is made of

| Part | Options |
| --- | --- |
| **Tag** | A Zendesk tag (suggestions load from Zendesk), or **Any tag** to match on conditions alone |
| **Conditions** (optional) | Organization, priority, status, group, and one custom ticket field equal to a value |
| **Channel** | Any public channel, or a private channel the bot has been invited to |
| **Alert types** | One or more of the types below |

Within one condition, any listed value matches (for example, priority *high* or *urgent*). Across conditions, every condition must match. A rule with **Any tag** must have at least one condition, so it can never fire on every ticket.

## Alert types

| Type | Fires when |
| --- | --- |
| New Ticket | A matching ticket was created since the previous poll |
| Ticket Update | A matching ticket gets a new public comment from the customer (internal notes added after it don't hide it) |
| SLA Reply Time | A reply-time SLA (first or next reply) crosses a warning threshold or breaches |
| SLA Resolution Time | A resolution-time SLA crosses a warning threshold or breaches |
| SLA Deadline (All Types) | Either of the two above |

SLA thresholds are set by an admin; see [SLA alerts and board](sla.md).

TicketPulse polls Zendesk every 5 minutes. Each poll looks back to the start of the previous poll, plus 5 minutes because Zendesk search can take a few minutes to index a change, so nothing created or updated between polls is missed. Each alert is sent once per rule: a ticket seen again in that overlap is not re-alerted, and a ticket that matches two of your rules (for example `vip` and `enterprise`, posting to different channels) alerts through both. If Slack rejects an alert, it is retried on the following polls for up to an hour. An SLA alert repeats only when the SLA reaches a new threshold or a new countdown starts, for example a new next-reply SLA after the customer writes back.

## Preview before saving

In the **Add Alert Rule** dialog, click **Preview on last 7 days**. TicketPulse checks the rule against tickets updated in the last week (up to 300) and shows how many would have matched, with examples. Use it to catch a rule that is too broad before it floods a channel.

## Acknowledging an alert

Every alert has an **Acknowledge** button. Pressing it:

1. Assigns the ticket in Zendesk to the agent whose Zendesk email matches the Slack email of the person who pressed it.
2. Adds an internal note to the ticket recording the acknowledgment. Zendesk credits the note to the OAuth client's user (see [Connect Zendesk](../setup/zendesk.md)).
3. Logs who acknowledged and how long it took. **Admin > Diagnostics** shows these.

## Why didn't my alert fire?

**Admin > Diagnostics > Skipped alerts** lists every alert TicketPulse decided not to send, with the reason in plain words, for example "Already alerted for this SLA tier" or "Update wasn't a new public comment from the customer". Filter by reason or ticket number.
