-- +goose Up
-- Indexes for the queries the poller, alert history and daily alert log run on
-- every cycle or page load; without them each one scanned its whole table.
CREATE INDEX IF NOT EXISTS idx_alert_logs_timestamp ON alert_logs(timestamp);
CREATE INDEX IF NOT EXISTS idx_alert_logs_user_ticket ON alert_logs(user_id, ticket_id, alert_type, timestamp);
CREATE INDEX IF NOT EXISTS idx_alert_logs_ticket ON alert_logs(ticket_id, timestamp);
CREATE INDEX IF NOT EXISTS idx_skipped_alerts_created ON skipped_alerts(created_at);
CREATE INDEX IF NOT EXISTS idx_acknowledgment_logs_at ON acknowledgment_logs(acknowledged_at);
CREATE INDEX IF NOT EXISTS idx_user_tag_alerts_user ON user_tag_alerts(user_id);
CREATE INDEX IF NOT EXISTS idx_user_tag_alerts_tag ON user_tag_alerts(tag);

-- The poller re-evaluates every open ticket every 5 minutes, so the same skip
-- (same ticket, user, rule type, reason, metric and label) used to be written
-- up to 288 times a day. Keep one row per skip per UTC day.
DELETE FROM skipped_alerts WHERE id NOT IN (
    SELECT MIN(id) FROM skipped_alerts
    GROUP BY ticket_id, user_id, alert_type, skip_reason,
             COALESCE(metric_type, ''), COALESCE(label, ''), date(created_at)
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_skipped_alerts_daily ON skipped_alerts(
    ticket_id, user_id, alert_type, skip_reason,
    COALESCE(metric_type, ''), COALESCE(label, ''), date(created_at)
);

-- +goose Down
DROP INDEX IF EXISTS uq_skipped_alerts_daily;
DROP INDEX IF EXISTS idx_user_tag_alerts_tag;
DROP INDEX IF EXISTS idx_user_tag_alerts_user;
DROP INDEX IF EXISTS idx_acknowledgment_logs_at;
DROP INDEX IF EXISTS idx_skipped_alerts_created;
DROP INDEX IF EXISTS idx_alert_logs_ticket;
DROP INDEX IF EXISTS idx_alert_logs_user_ticket;
DROP INDEX IF EXISTS idx_alert_logs_timestamp;
