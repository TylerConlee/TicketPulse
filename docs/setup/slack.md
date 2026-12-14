# Connect Slack

TicketPulse sends alerts, digests, and summaries through a Slack app you create in your workspace. The app uses **Socket Mode**: TicketPulse opens an outbound connection to Slack, so Slack never needs to reach your server.

## 1. Create the app from a manifest

1. Go to [api.slack.com/apps](https://api.slack.com/apps), click **Create New App**, and choose **From a manifest**.
2. Pick your workspace and paste this manifest:

    ```yaml
    display_information:
      name: TicketPulse
      description: Zendesk SLA and account alerts
    features:
      bot_user:
        display_name: TicketPulse
        always_online: true
    oauth_config:
      scopes:
        bot:
          - chat:write
          - chat:write.public
          - channels:read
          - groups:read
          - users:read
          - users:read.email
    settings:
      interactivity:
        is_enabled: true
      socket_mode_enabled: true
      org_deploy_enabled: false
      token_rotation_enabled: false
    ```

3. Create the app.

What the scopes are for:

| Scope | Used for |
| --- | --- |
| `chat:write` | Posting alerts, digests, and daily summaries |
| `chat:write.public` | Posting to public channels without inviting the bot first |
| `channels:read`, `groups:read` | Listing channels in TicketPulse's channel pickers |
| `users:read`, `users:read.email` | Linking TicketPulse users to Slack users by email, for DMs and the Acknowledge button |

Interactivity powers the **Acknowledge** button on alerts.

**Optional: give the app TicketPulse's icon.** A manifest can't set an icon, so in **Basic Information > Display Information**, upload [the TicketPulse app icon](../assets/brand/app-icon-512.png) (512×512 PNG) and set **Background color** to `#A21CAF`. You can also use your own icon if you'd rather match your company's look.

## 2. Create the tokens

1. **App-level token:** in the app's settings, open **Basic Information > App-Level Tokens**, click **Generate Token and Scopes**, add the `connections:write` scope, and generate it. Copy the `xapp-…` token.
2. **Bot token:** open **Install App**, install the app to your workspace, and copy the **Bot User OAuth Token** (`xoxb-…`).

## 3. Enter them in TicketPulse

Paste both tokens in the setup wizard or under **Admin > Configuration > Slack**. Both are encrypted at rest. The Slack icon in TicketPulse's header turns green once Socket Mode connects.

## 4. Invite the bot to private channels

TicketPulse can post to any public channel. For a **private** channel, invite the bot first (`/invite @TicketPulse`), or the channel won't appear in pickers and posts will fail.

## 5. Link people to Slack

Each user links their Slack account on their **Profile** page, using their Slack email. Linking is needed for daily summaries, Customer Success digests, owner DMs, and to credit acknowledgments to the right person.

## Troubleshooting

| Symptom | Fix |
| --- | --- |
| Slack status stays red | Check the app-level token has `connections:write` and that Socket Mode is on. |
| A channel is missing from pickers | Invite the bot to the private channel. |
| `missing_scope` in the logs | Add the scope in **OAuth & Permissions**, then reinstall the app and update the bot token in TicketPulse if it changed. |
| Acknowledge does nothing | Turn on **Interactivity & Shortcuts** in the app settings. |
