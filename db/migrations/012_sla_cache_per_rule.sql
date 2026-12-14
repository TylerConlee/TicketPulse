-- +goose Up
-- SLA de-duplication was keyed by person, ticket and alert type, so when one
-- person had two SLA rules of the same type (say "vip" posting to #vip and
-- "enterprise" posting to #enterprise) and a ticket carried both tags, only the
-- first rule ever alerted. Key it by the rule's tag too. SQLite can't change a
-- table's constraints in place, so the table is rebuilt. Existing rows keep an
-- empty tag, which every rule treats as its own until the entry is replaced.
CREATE TABLE sla_alert_cache_new (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INT NOT NULL,
    ticket_id INT NOT NULL,
    alert_type VARCHAR(255) NOT NULL,
    metric_type VARCHAR(255),
    tag TEXT NOT NULL DEFAULT '',
    breach_at TIMESTAMP NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    label TEXT,
    UNIQUE(user_id, ticket_id, alert_type, tag),
    FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
INSERT INTO sla_alert_cache_new (id, user_id, ticket_id, alert_type, metric_type, tag, breach_at, created_at, label)
    SELECT id, user_id, ticket_id, alert_type, metric_type, '', breach_at, created_at, label FROM sla_alert_cache;
DROP TABLE sla_alert_cache;
ALTER TABLE sla_alert_cache_new RENAME TO sla_alert_cache;

-- +goose Down
CREATE TABLE sla_alert_cache_old (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INT NOT NULL,
    ticket_id INT NOT NULL,
    alert_type VARCHAR(255) NOT NULL,
    metric_type VARCHAR(255),
    breach_at TIMESTAMP NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    label TEXT,
    UNIQUE(user_id, ticket_id, alert_type),
    FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
INSERT OR IGNORE INTO sla_alert_cache_old (id, user_id, ticket_id, alert_type, metric_type, breach_at, created_at, label)
    SELECT id, user_id, ticket_id, alert_type, metric_type, breach_at, created_at, label FROM sla_alert_cache;
DROP TABLE sla_alert_cache;
ALTER TABLE sla_alert_cache_old RENAME TO sla_alert_cache;
