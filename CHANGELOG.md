# Changelog

Notable changes to TicketPulse. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/). Each release's section becomes its GitHub release notes (see [RELEASING.md](RELEASING.md)). Upgrade steps for each version are in the [upgrade guide](https://tylerconlee.github.io/TicketPulse/reference/upgrading/).

## [Unreleased]

### Added

- **Integrations page** (Admin > Integrations). One card per connected tool showing whether it's working, its last successful call and last error, what TicketPulse does with it and everything it writes there, with a live **Test** button. Slack's card also shows the Socket Mode connection that powers the Acknowledge button.
- Settings pages link to their setup guides.
- **Background jobs on Diagnostics.** Zendesk polling, daily summaries, the daily alert log, the tag list refresh, data cleanup and Customer Success sync now run on one scheduler. Diagnostics shows each job's status, last error, last and next run, and a **Run now** button.

### Changed

- Settings documents carry a schema version, in preparation for settings export and import.

## [1.0.0] - 2026-12-14

The first versioned release.

### Added

- **Zendesk OAuth.** TicketPulse connects with an OAuth client (client credentials grant), ahead of Zendesk deactivating API tokens on April 30, 2027. Existing API tokens keep working in a legacy mode with a countdown banner.
- **Sign in with Zendesk.** Agents and admins sign in with their Zendesk account, with optional automatic account creation. Google sign-in is now optional.
- **Customer Success.** Account health scores from Zendesk ticket activity, with explainable signals and editable weights; watched accounts; renewal windows; health-drop and gone-quiet alerts; a weekly digest for account owners. Organization fields are mapped in the UI.
- **Live SLA board.** Every open ticket with an active SLA target, grouped by time remaining, refreshed after each poll.
- **Alert rule conditions.** Rules can match on organization, priority, status, group and a custom field as well as tags, with a preview against the last 7 days.
- **Configurable SLA alert thresholds** and how long to keep alerting on old breaches.
- **Diagnostics page.** Polling health, Zendesk authentication, alerts sent, why alerts were skipped, and acknowledgment times.
- **Display timezone** for the web UI and daily alert log, with a per-person override on the profile.
- **Documentation site** at https://tylerconlee.github.io/TicketPulse/.
- **Versioned releases.** Images for amd64 and arm64 on GitHub Container Registry, tagged by version. The running version shows on Diagnostics, in the page footer and in `/healthz`.
- New logo and colors.

### Changed

- All timestamps are stored in UTC. Existing alert times are converted once at startup; see the upgrade guide, including `LEGACY_TIMEZONE`.
- The daily alert log's timezone setting is now the app-wide display timezone.
- SLA due times in Slack alerts show in each reader's own Slack timezone.
- Image tags: `latest` now means the latest release. Merges to `main` publish the `main` tag.

### Fixed

- Timezone settings silently fell back to UTC in the Docker image, which had no timezone data.
- Time-to-acknowledge was off by the server's UTC offset, and the daily alert log could count alerts on the wrong day, on servers not set to UTC.
- Unclosed Zendesk response bodies, unchecked errors and other issues found by the linter.

[Unreleased]: https://github.com/TylerConlee/TicketPulse/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/TylerConlee/TicketPulse/releases/tag/v1.0.0
