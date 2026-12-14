# First-run setup

The first person to sign in becomes TicketPulse's admin and goes through a short setup wizard. You can change everything later under **Admin > Configuration**.

## Before you start

Have these ready:

- [ ] A Zendesk OAuth client identifier and secret ([Connect Zendesk](../setup/zendesk.md))
- [ ] A Slack bot token (`xoxb-…`) and app-level token (`xapp-…`) ([Connect Slack](../setup/slack.md))

## The wizard

1. **Zendesk.** Enter your subdomain, choose **OAuth client**, and paste the identifier and secret. Click **Test connection**. TicketPulse shows the Zendesk user it will act as. Any internal notes it adds are credited to that user.
2. **Slack.** Paste the bot token and app-level token and test them.
3. **Review** your settings and finish.

Within a minute, TicketPulse connects to Slack and starts polling Zendesk. **Admin > Diagnostics** shows the first poll and the OAuth token's status.

## After setup

| Task | Where |
| --- | --- |
| Invite your team, or let Zendesk agents sign in automatically | [Sign-in](../setup/sign-in.md), **Admin > Users** |
| Create alert rules | [Alert rules](../features/alerts.md), **Alerts** |
| Tune SLA warning thresholds | [SLA alerts and board](../features/sla.md), **Admin > Configuration** |
| Turn on account health and renewals | [Customer Success](../features/customer-success.md), **Admin > Customer Success** |
| Link each user to their Slack account | **Profile** (needed for DMs and the Acknowledge button) |
