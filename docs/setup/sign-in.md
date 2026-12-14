# Sign-in

TicketPulse supports two sign-in methods. You can turn on either or both. At least one must be configured, or TicketPulse won't start.

| Method | Recommended for | Needs |
| --- | --- | --- |
| **Sign in with Zendesk** | Every deployment. Every TicketPulse user is a Zendesk agent, so it works everywhere. | The Zendesk OAuth client with the **Authorization code** grant |
| Sign in with Google | Teams on Google Workspace who prefer it | A Google OAuth client |

The first person ever to sign in becomes the admin. After that, unknown users are turned away unless an admin adds them under **Admin > Users**, or auto-provisioning is on (below).

## Sign in with Zendesk (recommended)

1. On the Zendesk OAuth client from [Connect Zendesk](zendesk.md), allow the **Authorization code** grant.
2. Add the redirect URL `https://<your TicketPulse URL>/auth/zendesk/callback`. It must match `BASE_URL` exactly.
3. That's it. The **Sign in with Zendesk** button appears on the login page as soon as the subdomain and OAuth client are configured, either in the web UI or through the `ZENDESK_*` environment variables.

How it behaves:

- Only Zendesk **agents and admins** can sign in. End users are rejected.
- TicketPulse uses the person's Zendesk token once, to read who they are, and then discards it.
- **Auto-provisioning (optional):** under **Admin > Configuration > Sign in with Zendesk**, tick *Create TicketPulse accounts automatically for Zendesk agents who sign in*. New agents get a regular agent account the first time they sign in, with no admin step.

## Sign in with Google (optional)

1. In Google Cloud Console, create an **OAuth client ID** of type *Web application*.
2. Add the authorized redirect URI `https://<your TicketPulse URL>/auth/google/callback`.
3. Set `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` and restart TicketPulse.

Google sign-in matches people to TicketPulse users by email.
