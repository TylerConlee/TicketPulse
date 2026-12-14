# Upgrading

Database migrations run automatically at startup. Before any upgrade, back up the database file, keep `SESSION_KEY` unchanged, and read the section for each version you're moving past. Releases follow [semantic versioning](https://semver.org/): within one major version (1.x) an upgrade never needs you to act unless a section below says so. Release notes are on the [releases page](https://github.com/TylerConlee/TicketPulse/releases).

## Upgrading to 1.0.0

1.0.0 is the first versioned release. If you've been running the `latest` image from Docker Hub, switch to `ghcr.io/tylerconlee/ticketpulse:1` (or `tylerconlee/ticketpulse:1` on Docker Hub). `latest` now means the latest release, and the code on `main` is published as the `main` tag. Everything below applies to 1.0.0.

### Timestamps move to UTC

TicketPulse now stores every time in UTC and shows times in a display timezone you choose. Earlier versions wrote alert times in the server's local time but everything else in UTC, so on a server not set to UTC, time-to-acknowledge was off by the UTC offset and the daily alert log could count alerts on the wrong day.

- **Existing alert times are converted once, at startup.** TicketPulse works out the zone they were written in: `LEGACY_TIMEZONE` if you set it, otherwise the server's zone (`TZ` or `/etc/localtime`). The Docker image had no timezone data before this release, so Docker deployments ran in UTC even with `TZ` set, and nothing is converted for them. The startup log shows a line such as `Data migration utc_alert_timestamps: converted 1234 alert timestamps to UTC from TZ=America/Chicago`.
- **Set `LEGACY_TIMEZONE` before upgrading if the server's timezone ever changed** while TicketPulse was running on it, to the zone it ran in for most of that time, for example `LEGACY_TIMEZONE=America/Chicago`. You can remove it after the upgrade.
- **Display timezone.** The daily alert log's timezone setting is now the app-wide **Display timezone** under **Admin > Configuration > General Settings**, and your existing choice carries over. It sets where a day starts for the daily alert log and "alerts today", and how times are shown in the web UI. Each person's profile timezone overrides it for what they see.
- **Timezone settings now work in Docker.** Timezone data is built into TicketPulse. Before this, named timezones such as `America/New_York` silently fell back to UTC in the Docker image.
- **Slack.** SLA due times in alerts now use Slack's date formatting, so each person sees them in their own Slack timezone.
- **New migration.** `009_data_migrations` adds a small table recording one-time data conversions.

### OAuth, Sign in with Zendesk and Customer Success

- **Zendesk authentication.** Existing deployments keep running on their API token in legacy mode, with a countdown banner for admins. Zendesk deactivates all API tokens on April 30, 2027. Switch to an OAuth client before then: see [Migrating from an API token](../setup/zendesk.md#migrating-from-an-api-token).
- **Sign-in.** Google sign-in is now optional. To add Sign in with Zendesk, allow the Authorization code grant on the OAuth client and add the redirect URL (see [Sign-in](../setup/sign-in.md)).
- **New migrations.** `007_customer_success` adds the Customer Success tables. `008_alert_rule_conditions` adds an empty `conditions` column to alert rules, so existing rules behave exactly as before.
- **SLA thresholds.** Now configurable. The defaults match the previous fixed thresholds, so nothing changes until you edit them.
- **Customer Success** is off until an admin turns it on.
