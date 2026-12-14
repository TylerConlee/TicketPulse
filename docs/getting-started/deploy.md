# Deploy TicketPulse

TicketPulse runs as one container with a SQLite database file. Any host that runs Docker works: a small VM, a container service, or Kubernetes.

## Requirements

- Docker (or any OCI container runtime).
- A persistent volume for the database file.
- A public HTTPS URL for the web UI, for example `https://ticketpulse.example.com`, usually through a reverse proxy or load balancer that terminates TLS. Sign in with Zendesk redirects back to this URL.
- A Zendesk account where you can create an OAuth client ([Connect Zendesk](../setup/zendesk.md)).
- A Slack workspace where you can create an app ([Connect Slack](../setup/slack.md)).

## 1. Generate a session key

```bash
openssl rand -base64 32
```

!!! warning "Keep this key stable"
    `SESSION_KEY` signs sessions **and encrypts the secrets TicketPulse stores** (OAuth client secret, Slack tokens). If you change it, stored secrets can no longer be read and you'll have to re-enter them. Store it in your secret manager.

## 2. Create an environment file

```env
SESSION_KEY=<the key from step 1>
BASE_URL=https://ticketpulse.example.com
DB_FILEPATH=/data/ticketpulse.db
GO_ENV=production

# Lets the first admin use Sign in with Zendesk before anything is configured.
ZENDESK_SUBDOMAIN=yourcompany
ZENDESK_OAUTH_CLIENT_ID=ticketpulse
ZENDESK_OAUTH_CLIENT_SECRET=<secret>
```

At least one sign-in method must be configured at startup: the three `ZENDESK_*` values (recommended) or Google's `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET`. See [Sign-in](../setup/sign-in.md) and the full [configuration reference](../reference/configuration.md).

## 3. Run it

=== "Docker Compose"

    ```yaml
    services:
      ticketpulse:
        image: tylerconlee/ticketpulse:latest
        ports:
          - "127.0.0.1:8080:8080"
        env_file: .env
        volumes:
          - ticketpulse-data:/data
        restart: unless-stopped
        read_only: true
        tmpfs:
          - /tmp
    volumes:
      ticketpulse-data:
    ```

    ```bash
    docker compose up -d
    ```

=== "Docker"

    ```bash
    docker run -d --name ticketpulse \
      -p 127.0.0.1:8080:8080 \
      --env-file .env \
      -v ticketpulse-data:/data \
      tylerconlee/ticketpulse:latest
    ```

=== "Build from source"

    ```bash
    git clone https://github.com/TylerConlee/TicketPulse.git
    cd TicketPulse
    docker build -t ticketpulse .
    ```

TicketPulse listens on port 8080. Put your reverse proxy in front of it and point `BASE_URL` at the public address. If the proxy's address isn't the client's, set `TRUSTED_PROXY_CIDRS` so sign-in rate limiting sees real client IPs.

## 4. Check it's running

```bash
curl -s https://ticketpulse.example.com/healthz
```

Then open the URL in a browser and sign in. The first person to sign in becomes the admin and is taken to the [first-run setup](first-run.md).

## Backups

Everything lives in the database file at `DB_FILEPATH`. Back up that file (and keep `SESSION_KEY` safe) and you can restore TicketPulse anywhere.
