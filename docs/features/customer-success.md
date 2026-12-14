# Customer Success

Customer Success turns Zendesk organizations into accounts with a health score, renewal tracking, watch alerts, and a weekly digest for account owners. It's off by default. An admin turns it on under **Admin > Customer Success**.

It needs nothing beyond Zendesk. Company-specific meaning comes from which **organization fields** you map. TicketPulse only reads organizations and never writes to them.

!!! note "Zendesk permissions"
    The ticket sync uses Zendesk's incremental export, which is admin-only. The OAuth client must be created by a Zendesk admin (see [Connect Zendesk](../setup/zendesk.md)).

## 1. Map your organization fields

Pick which Zendesk organization fields hold each value. The dropdowns load your fields live from Zendesk. Leave any you don't track unmapped; it's simply not shown.

| TicketPulse value | Typical field | Accepted formats |
| --- | --- | --- |
| Renewal date | "Renewal date" (date field) | Date field, or text such as `2027-03-31` or `03/31/2027` |
| Contract value | "ARR" (decimal field) | Number, decimal, or text such as `$120,000` |
| Tier | "Plan" (dropdown) | Any dropdown or text |
| Account owner | "CSM email" (text) | Email or name matching a TicketPulse user |

If your commercial data lives in a CRM, the simplest route is your CRM's Zendesk integration copying those properties into organization fields, which you then map here.

You can also assign an owner per account on its page. That overrides the mapped field.

## 2. Understand the health score

Every account starts at **100**. Each signal subtracts (or adds) points per occurrence, up to a cap, so one noisy factor can't zero an account.

| Signal | Default points | Default cap |
| --- | --- | --- |
| Open high or urgent ticket | -8 each | -24 |
| Open escalation (a ticket with one of your escalation tags) | -8 each | -24 |
| SLA breach in the last 30 days | -6 each | -24 |
| Bad CSAT in the last 90 days | -10 each | -30 |
| Good CSAT in the last 90 days | +2 each | +10 |
| Each open ticket beyond 3 | -2 each | -10 |
| Volume spike: more than twice the usual monthly volume | -10 | once |
| Gone quiet: no tickets in 60 days | -10 | once |

Bands: **80+ healthy**, **60 to 79 watch**, **below 60 at risk**. Every weight and cap is editable. Each account page shows exactly which signals moved its score, so the number is always explainable.

## 3. Alerts and digest

| Alert | Goes to | When |
| --- | --- | --- |
| New ticket on a watched account | The account's channel, or the default CS channel | Within 5 minutes of the ticket being created |
| Health drop | Same | The score falls by 15+ points in 7 days (watched accounts and accounts in their renewal window) |
| Gone quiet | Same | A watched account has no tickets for the silence period |
| Renewal window | Default CS channel and a DM to the owner | The account enters its renewal window (default 90 days) |
| Weekly digest | DM to each owner | The day and time you choose |

Each alert is sent once. The first sync loads history (180 days by default) and never sends alerts.

## Watching an account

On any account page, tick **Watch this account** and optionally choose a channel. Watched accounts also get a star on the SLA board and can be filtered there.

## What gets stored

Ticket metadata only (status, priority, tags, CSAT score, timestamps) plus the organization fields you map. Recent tickets on an account page, including subjects, are loaded live from Zendesk and never stored. See [Data TicketPulse stores](../reference/data.md).
