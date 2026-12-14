<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="static/brand/logo-dark.svg">
    <img src="static/brand/logo.svg" alt="TicketPulse" height="64">
  </picture>
</h1>

TicketPulse is a Zendesk and Slack companion for support and customer success teams. It provides SLA alerting, rule-based notifications, a live SLA board, account health scoring, and configurable daily summaries, with a web UI for managing users, rules and settings.

TicketPulse is company-agnostic: it works with any Zendesk account. Anything company-specific (which organization fields hold renewal dates or contract value, which tags mean "escalated", SLA alert tiers) is configured in the web UI.

**Documentation:** <https://tylerconlee.github.io/TicketPulse/> covers deployment, connecting Zendesk and Slack, every feature, and configuration. The source is in [`docs/`](docs/); to preview it locally, run `pip install -r docs/requirements.txt` and then `zensical serve`.

## Features

- **SLA Monitoring** -- Polls Zendesk for tickets approaching or breaching SLA targets and sends alerts to Slack. Alert tiers (default 3h/2h/1h/30m/15m) and the breach cutoff are configurable.
- **Alert Rules** -- Per-user rules that notify Slack channels on new tickets, customer updates or SLA milestones. Match on a tag and/or conditions (organization, priority, status, group, custom field), and preview a rule against the last 7 days before saving.
- **Live SLA Board** -- Every open ticket with an active SLA target, grouped by urgency with live countdowns, pushed to the browser after each poll. Filter by mine, unassigned or watched accounts.
- **Customer Success** -- Account health scores from ticket volume, priority, escalations, SLA breaches and CSAT, with a transparent breakdown and 90-day trend; renewal-window tracking; watched-account Slack alerts (new tickets, health drops, silence); and a weekly digest DM for account owners.
- **Daily Summaries** -- Scheduled daily ticket summaries delivered via Slack DM, with configurable work hours, timezone, and tag/ticket filters.
- **Diagnostics** -- Polling and OAuth token health, alert volume, a skipped-alert explorer that explains why alerts didn't fire, and acknowledgment response times.
- **Sign in with Zendesk** -- Zendesk agents sign in with their Zendesk account (Google sign-in remains available).

## Architecture

```
main.go                   Application entry point and HTTP routing
├── handlers/             HTTP handlers, auth middleware (Google OAuth)
├── services/
│   ├── zendesk.go        Zendesk API client, ticket polling, SLA processing
│   ├── zendesk_auth.go   OAuth client credentials, token cache, legacy token mode
│   ├── sla_thresholds.go Configurable SLA alert tiers
│   ├── rule_*.go         Alert rule conditions, rule builder lookups, preview
│   ├── board.go          Live SLA board snapshot
│   ├── cs_*.go           Customer Success sync, health scoring, alerts, digest
│   ├── health.go         Runtime health for the diagnostics page
│   ├── slack.go          Slack client, Socket Mode, alert delivery
│   ├── scheduler.go      Daily summary scheduler
│   ├── summary.go        Zendesk search and daily summary generation
│   ├── polling.go        Testable polling service
│   ├── dashboard.go      Dashboard statistics queries
│   ├── config_cache.go   TTL-backed configuration cache
│   ├── comment_fetcher.go Rate-limited comment fetching
│   └── ticket_context.go Ticket enrichment (requester, org)
├── models/               Data models and database access (users, alerts, config)
├── db/                   Database interface, SQLite initialization, migrations
├── middlewares/          SSE server, notification middleware
├── logging/              Area-based debug logging
├── templates/            HTML templates (dashboard, profile, admin)
└── static/               CSS, JavaScript, images, vendor libraries
```

## Prerequisites

- **Go 1.25+**
- **Zendesk OAuth client** (see [Zendesk authentication](#zendesk-authentication))
- **Slack app** with Bot Token and App Token (Socket Mode enabled)
- Optional: **Google OAuth credentials** if you want Google sign-in in addition to (or instead of) Sign in with Zendesk

## Setup

1. **Clone the repository:**

   ```bash
   git clone https://github.com/TylerConlee/TicketPulse.git
   cd TicketPulse
   ```

2. **Create a `.env` file** in the project root (see `.env.example`):

   ```env
   SESSION_KEY=a-random-base64-session-key
   DB_FILEPATH=ticketpulse.db
   BASE_URL=https://ticketpulse.example.com

   # Sign in with Zendesk (and the API connection) can be bootstrapped here:
   ZENDESK_SUBDOMAIN=yourcompany
   ZENDESK_OAUTH_CLIENT_ID=ticketpulse
   ZENDESK_OAUTH_CLIENT_SECRET=...

   # Optional Google sign-in
   GOOGLE_CLIENT_ID=
   GOOGLE_CLIENT_SECRET=
   ```

   At least one sign-in method (Zendesk or Google) must be configured. The first person to sign in becomes the admin.

   `DEBUG_AREAS` controls verbose logging. Options: `zendesk`, `sla`, `cache`, `slack`, `polling`, `tags`, `scheduler`, `db`, or `all`. Leave empty to disable debug logging.

3. **Run the application:**

   ```bash
   go run .
   ```

   The server starts on `http://localhost:8080`. Sign in, then finish Zendesk and Slack setup in the setup wizard or under Admin > Configuration.

4. **Build a binary:**

   ```bash
   go build -o ticketpulse .
   ```

## Docker

Released images for amd64 and arm64 are on GitHub Container Registry. Pin the major version (`:1`) to get fixes and features without upgrades that need you to act. See [Deploy TicketPulse](https://tylerconlee.github.io/TicketPulse/getting-started/deploy/) for the tags, and [CHANGELOG.md](CHANGELOG.md) for what's in each release.

```bash
docker run -p 8080:8080 \
  -e ZENDESK_SUBDOMAIN=... \
  -e ZENDESK_OAUTH_CLIENT_ID=... \
  -e ZENDESK_OAUTH_CLIENT_SECRET=... \
  -e BASE_URL=https://ticketpulse.example.com \
  -e SESSION_KEY=... \
  -e DB_FILEPATH=/data/ticketpulse.db \
  -v ticketpulse-data:/data \
  ghcr.io/tylerconlee/ticketpulse:1
```

To build the image yourself: `make docker-build VERSION=dev`. Maintainers: see [RELEASING.md](RELEASING.md).

## Running Tests

```bash
go test -race ./...
```

Tests use an in-memory SQLite database and mock HTTP servers for Zendesk API calls. See `testutil/` for shared test helpers.

## Zendesk authentication

Zendesk is retiring API tokens: existing accounts could no longer create new ones after October 27, 2026, and **all API tokens are permanently deactivated on April 30, 2027**. TicketPulse authenticates with an OAuth client using the client credentials grant.

1. Sign in to Zendesk as the agent TicketPulse should act as. A dedicated service account is best: Zendesk credits every internal note and ticket update made with these tokens to the OAuth client's creator. The account needs admin rights for Customer Success (the incremental ticket export is admin-only).
2. Admin Center > Apps and integrations > APIs > OAuth Clients > **Add OAuth client**.
3. Client kind **Confidential**. Allow the **Client credentials** grant. For Sign in with Zendesk, also allow **Authorization code** and add the redirect URL `{BASE_URL}/auth/zendesk/callback`.
4. Allowed scopes: `read` and `write` (write is only used by the Slack Acknowledge button to assign the ticket and add an internal note).
5. Enter the identifier and secret in the setup wizard (or Admin > Configuration) and click **Test connection**. TicketPulse shows the Zendesk user its actions will be credited to.

Access tokens are cached, renewed before they expire, and re-requested automatically if Zendesk rejects one as `invalid_token`. The client secret is encrypted at rest.

### Migrating an existing deployment

Existing deployments keep working on their API token in **legacy mode**, and admins see a countdown banner. To migrate, create the OAuth client above, switch Admin > Configuration > Zendesk > Authentication to **OAuth client**, test, and save. No restart is needed.

## Customer Success

Turn it on under Admin > Customer Success, then map the Zendesk **organization fields** that hold renewal date, contract value/ARR, tier and account owner (an email or name matching a TicketPulse user). Unmapped values are simply not shown. TicketPulse only reads organizations; it never writes to them.

- Organizations sync hourly. Ticket metadata (status, priority, tags, CSAT, timestamps; no subjects or requester data) syncs every 5 minutes through the cursor-based incremental export. The first sync backfills `history_days` (default 180) and never sends alerts.
- **Health score:** every account starts at 100 and loses capped points for open high/urgent tickets, open escalations (tickets with your escalation tags), SLA breaches (30 days), bad CSAT (90 days), a large open backlog, a volume spike, or going quiet. Good CSAT adds points. Bands: 80+ healthy, 60-79 watch, below 60 at risk. All weights and caps are editable, and each account page shows exactly which signals moved its score.
- **Alerts** (Slack): new tickets on watched accounts, a health drop of N points in 7 days, silence, and accounts entering their renewal window (default 90 days), which also DMs the owner. Each alert is sent once.
- **Weekly digest:** owners with a linked Slack user get a DM ranking their at-risk and renewing accounts.

## Configuration

Zendesk and Slack settings are stored in the database and managed through the web UI at `/admin/configuration`. Required configuration keys:

| Key | Description |
|-----|-------------|
| `zendesk_subdomain` | Your Zendesk subdomain (e.g. `mycompany`) |
| `zendesk_oauth_client_id` | Zendesk OAuth client identifier |
| `zendesk_oauth_client_secret` | Zendesk OAuth client secret (encrypted at rest) |
| `zendesk_email` / `zendesk_api_key` | Legacy API-token auth only (stops working April 30, 2027) |
| `slack_bot_token` | Slack Bot User OAuth Token (`xoxb-...`) |
| `slack_app_token` | Slack App-Level Token for Socket Mode (`xapp-...`) |

## Environment Variables

| Variable | Required | Description |
|----------|----------|-------------|
| `ZENDESK_SUBDOMAIN` | No* | Zendesk subdomain; used when not set in the web UI |
| `ZENDESK_OAUTH_CLIENT_ID` | No* | Zendesk OAuth client identifier; used when not set in the web UI |
| `ZENDESK_OAUTH_CLIENT_SECRET` | No* | Zendesk OAuth client secret; used when not set in the web UI |
| `ZENDESK_OAUTH_SCOPE` | No | OAuth scope (default `read write`) |
| `GOOGLE_CLIENT_ID` | No* | Google OAuth 2.0 Client ID (enables Google sign-in) |
| `GOOGLE_CLIENT_SECRET` | No* | Google OAuth 2.0 Client Secret |
| `BASE_URL` | Recommended | Public URL, used for OAuth redirects and Slack links |
| `SESSION_KEY` | Yes | Secret key for session cookie encryption |
| `DB_FILEPATH` | Yes | Path to the SQLite database file |
| `DEBUG_AREAS` | No | Comma-separated debug logging areas |

\* At least one sign-in method is required: either the three `ZENDESK_*` values (or the same settings saved in the web UI) for Sign in with Zendesk, or both `GOOGLE_*` values.
