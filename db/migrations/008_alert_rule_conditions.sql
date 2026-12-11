-- +goose Up
-- Optional rule conditions (organization, priority, group, status, custom field)
-- stored as JSON. Empty means "tag only", which is how every existing rule works.
ALTER TABLE user_tag_alerts ADD COLUMN conditions TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE user_tag_alerts DROP COLUMN conditions;
