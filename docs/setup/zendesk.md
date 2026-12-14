# Connect Zendesk

TicketPulse connects to Zendesk with an **OAuth client** using the client credentials grant. The same client also powers [Sign in with Zendesk](sign-in.md).

!!! info "Why not an API token?"
    Zendesk is retiring API tokens. Existing accounts could no longer create them after October 27, 2026, and **all API tokens are permanently deactivated on April 30, 2027**. TicketPulse still accepts an existing token in a legacy mode (see [Migrating from an API token](#migrating-from-an-api-token)), but new setups should use OAuth.

## 1. Choose the Zendesk user TicketPulse acts as

Zendesk credits everything done with the OAuth client's tokens, such as internal notes added when someone presses **Acknowledge**, to **the user who created the client**. Create the client while signed in as a dedicated service account, for example `ticketpulse@yourcompany.com`, rather than a person.

That account should be a Zendesk **admin** if you plan to use [Customer Success](../features/customer-success.md), because Zendesk's incremental ticket export is admin-only. For alerts and the SLA board alone, an agent is enough.

## 2. Create the OAuth client

1. In Zendesk, go to **Admin Center > Apps and integrations > APIs > OAuth Clients** and click **Add OAuth client**.
2. Fill in a name (for example "TicketPulse") and an identifier (for example `ticketpulse`).
3. **Client kind:** Confidential.
4. **Grants:** allow **Client credentials**. To use Sign in with Zendesk (recommended), also allow **Authorization code** and add the redirect URL:

    ```text
    https://<your TicketPulse URL>/auth/zendesk/callback
    ```

5. **Scopes:** allow `read` and `write`. TicketPulse uses `write` only to assign a ticket and add an internal note when someone presses **Acknowledge** in Slack.
6. Save, then copy the **identifier** and the **secret**. Zendesk shows the secret only once.

## 3. Enter it in TicketPulse

Enter the subdomain, identifier, and secret in the setup wizard or under **Admin > Configuration > Zendesk**, choose **OAuth client**, and click **Test connection**. A successful test shows the Zendesk user TicketPulse will act as.

You can also provide the same values as `ZENDESK_SUBDOMAIN`, `ZENDESK_OAUTH_CLIENT_ID`, and `ZENDESK_OAUTH_CLIENT_SECRET` environment variables. Values saved in the web UI take precedence.

## How tokens are handled

- TicketPulse requests short-lived access tokens with the client credentials grant, caches them, and renews them before they expire.
- If Zendesk rejects a token as `invalid_token` (for example after the secret is rotated), TicketPulse requests a new one and retries once.
- The client secret is encrypted at rest with your `SESSION_KEY`.
- **Admin > Diagnostics** shows when the current token was issued and when it expires, plus the last error if a request failed.

## Migrating from an API token

Deployments set up before the OAuth migration keep working on their API token in **legacy mode**, and admins see a countdown banner. To switch:

1. Create the OAuth client (steps 1 and 2 above).
2. In **Admin > Configuration > Zendesk**, change **Authentication** to **OAuth client**, paste the identifier and secret, and click **Test connection**.
3. Save. No restart is needed. The next poll uses OAuth.

## Troubleshooting

| Message | Fix |
| --- | --- |
| *Zendesk rejected the OAuth client identifier or secret* | Check for spaces when pasting. If the secret was lost, regenerate it on the OAuth client in Zendesk. |
| *This OAuth client isn't allowed to use the client credentials grant* | Make the client **Confidential** and allow the **Client credentials** grant. |
| *The requested scope is outside the client's allowed scopes* | Allow `read` and `write` on the client, or change the scope under **Scope** in TicketPulse. |
| Customer Success sync fails with a 403 | The client's creator isn't a Zendesk admin. Recreate the client from an admin service account. |
