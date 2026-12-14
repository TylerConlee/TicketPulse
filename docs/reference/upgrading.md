# Upgrading

Database migrations run automatically at startup. Back up the database file before upgrading, and keep `SESSION_KEY` unchanged.

## Upgrading to the OAuth and Customer Success release

- **Zendesk authentication.** Existing deployments keep running on their API token in legacy mode, with a countdown banner for admins. Zendesk deactivates all API tokens on April 30, 2027. Switch to an OAuth client before then: see [Migrating from an API token](../setup/zendesk.md#migrating-from-an-api-token).
- **Sign-in.** Google sign-in is now optional. To add Sign in with Zendesk, allow the Authorization code grant on the OAuth client and add the redirect URL (see [Sign-in](../setup/sign-in.md)).
- **New migrations.** `007_customer_success` adds the Customer Success tables. `008_alert_rule_conditions` adds an empty `conditions` column to alert rules, so existing rules behave exactly as before.
- **SLA thresholds.** Now configurable. The defaults match the previous fixed thresholds, so nothing changes until you edit them.
- **Customer Success** is off until an admin turns it on.
