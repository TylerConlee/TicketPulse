# Configuration

Most settings live in the database and are managed in the web UI. Environment variables cover what's needed before anyone can sign in, plus runtime options.

## Environment variables

| Variable | Required | Description |
| --- | --- | --- |
| `SESSION_KEY` | Yes in production | Base64 key (`openssl rand -base64 32`). Signs sessions and encrypts stored secrets. Keep it stable. |
| `BASE_URL` | Recommended | Public URL of the web UI. Used for OAuth redirects and links in Slack. Defaults to `http://localhost:8080`. |
| `DB_FILEPATH` | Yes | Path to the SQLite database file. |
| `GO_ENV` | No | Set to `production` to require a `SESSION_KEY` of at least 32 bytes and warn when `BASE_URL` isn't HTTPS. |
| `ZENDESK_SUBDOMAIN` | One sign-in method required\* | Zendesk subdomain, used when not set in the web UI. |
| `ZENDESK_OAUTH_CLIENT_ID` | \* | Zendesk OAuth client identifier, used when not set in the web UI. |
| `ZENDESK_OAUTH_CLIENT_SECRET` | \* | Zendesk OAuth client secret, used when not set in the web UI. |
| `ZENDESK_OAUTH_SCOPE` | No | OAuth scope. Default `read write`. |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | \* | Enable Sign in with Google. |
| `TRUSTED_PROXY_CIDRS` | No | Comma-separated CIDRs of your reverse proxies, so sign-in rate limiting uses real client IPs. |
| `ZENDESK_RATE_LIMIT_MS` | No | Delay between comment-fetch requests to Zendesk. Default 100. |
| `LOG_FORMAT` | No | `json` for JSON logs; text otherwise. |
| `TEMPLATE_RELOAD` | No | `true` re-reads page templates on every request (development only). By default they are parsed once at first use. |
| `LEGACY_TIMEZONE` | No | Only for upgrades: the zone this server ran in before stored times moved to UTC. See [Upgrading](upgrading.md#timestamps-move-to-utc). |
| `LOG_FILE` | No | Also write logs to this file. |
| `DEBUG_AREAS` | No | Verbose logging: `zendesk`, `sla`, `cache`, `slack`, `polling`, `tags`, `scheduler`, `db`, or `all`. |
| `SLACK_DEBUG` | No | `true` logs Slack client debug output. |

\* At least one sign-in method must be configured: the three `ZENDESK_*` values (or the same settings saved in the web UI), or both `GOOGLE_*` values. TicketPulse won't start without one.

## Settings in the web UI

| Area | Where |
| --- | --- |
| Zendesk connection, Sign in with Zendesk, auto-provisioning | Admin > Configuration > Zendesk |
| Slack tokens | Admin > Configuration > Slack |
| SLA warning thresholds | Admin > Configuration > SLA alert thresholds |
| Display timezone | Admin > Configuration > General Settings |
| Daily alert log | Admin > Configuration > Daily Alert Log |
| Customer Success (field mapping, health model, alerts, digest) | Admin > Customer Success |
| Users and roles | Admin > Users |
| Alert rules | Alerts |
| Personal daily summary, Slack link | Profile |

Secrets saved in the web UI (OAuth client secret, Slack tokens, a legacy API token) are encrypted at rest with `SESSION_KEY`. If `SESSION_KEY` changes, those secrets can no longer be decrypted: TicketPulse reports them as missing, and you re-enter them in Settings.

Times are stored in UTC. They are shown in the display timezone, or in the timezone on each person's profile if they set one. The server's own timezone setting doesn't affect TicketPulse.
