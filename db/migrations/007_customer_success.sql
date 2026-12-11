-- +goose Up
-- Customer Success: organization snapshot synced from Zendesk. Only the fields an
-- admin maps (renewal date, contract value, tier, owner) are stored.
CREATE TABLE IF NOT EXISTS cs_orgs (
    org_id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    tags TEXT NOT NULL DEFAULT '',
    renewal_date TEXT NOT NULL DEFAULT '',
    contract_value REAL NOT NULL DEFAULT 0,
    tier TEXT NOT NULL DEFAULT '',
    owner_ref TEXT NOT NULL DEFAULT '',
    zendesk_updated_at TEXT NOT NULL DEFAULT '',
    synced_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- TicketPulse-local account settings (never written back to Zendesk).
CREATE TABLE IF NOT EXISTS cs_org_settings (
    org_id INTEGER PRIMARY KEY,
    watched BOOLEAN NOT NULL DEFAULT 0,
    watch_channel_id TEXT NOT NULL DEFAULT '',
    watch_channel_name TEXT NOT NULL DEFAULT '',
    owner_user_id INTEGER,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY(owner_user_id) REFERENCES users(id) ON DELETE SET NULL
);

-- Ticket metadata for health scoring. No subjects, descriptions or requester data.
CREATE TABLE IF NOT EXISTS cs_ticket_facts (
    ticket_id INTEGER PRIMARY KEY,
    org_id INTEGER,
    status TEXT NOT NULL DEFAULT '',
    priority TEXT NOT NULL DEFAULT '',
    csat TEXT NOT NULL DEFAULT '',
    tags TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cs_ticket_facts_org ON cs_ticket_facts(org_id, created_at);

CREATE TABLE IF NOT EXISTS cs_sla_breaches (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ticket_id INTEGER NOT NULL,
    metric TEXT NOT NULL,
    breach_at DATETIME NOT NULL,
    recorded_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(ticket_id, metric, breach_at)
);

CREATE TABLE IF NOT EXISTS cs_health_snapshots (
    org_id INTEGER NOT NULL,
    snapshot_date DATE NOT NULL,
    score INTEGER NOT NULL,
    band TEXT NOT NULL,
    PRIMARY KEY (org_id, snapshot_date)
);

-- Dedup log for account alerts (new ticket, health drop, silence, renewal).
CREATE TABLE IF NOT EXISTS cs_alert_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    org_id INTEGER NOT NULL,
    kind TEXT NOT NULL,
    ref TEXT NOT NULL,
    sent_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(org_id, kind, ref)
);

-- +goose Down
DROP TABLE IF EXISTS cs_alert_log;
DROP TABLE IF EXISTS cs_health_snapshots;
DROP TABLE IF EXISTS cs_sla_breaches;
DROP INDEX IF EXISTS idx_cs_ticket_facts_org;
DROP TABLE IF EXISTS cs_ticket_facts;
DROP TABLE IF EXISTS cs_org_settings;
DROP TABLE IF EXISTS cs_orgs;
