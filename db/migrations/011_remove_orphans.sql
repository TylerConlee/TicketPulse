-- +goose Up
-- Foreign keys were never enforced (SQLite needs PRAGMA foreign_keys per
-- connection), so deleting a user left its rows behind. Enforcement is now on;
-- clean up what ON DELETE CASCADE / SET NULL would have done.
DELETE FROM user_tag_alerts WHERE user_id NOT IN (SELECT id FROM users);
DELETE FROM sla_alert_cache WHERE user_id NOT IN (SELECT id FROM users);
DELETE FROM daily_summary_log WHERE user_id NOT IN (SELECT id FROM users);
DELETE FROM skipped_alerts WHERE user_id NOT IN (SELECT id FROM users);
DELETE FROM alert_logs WHERE user_id NOT IN (SELECT id FROM users);
UPDATE acknowledgment_logs SET alert_log_id = NULL
    WHERE alert_log_id IS NOT NULL AND alert_log_id NOT IN (SELECT id FROM alert_logs);
UPDATE cs_org_settings SET owner_user_id = NULL
    WHERE owner_user_id IS NOT NULL AND owner_user_id NOT IN (SELECT id FROM users);

-- +goose Down
SELECT 1;
