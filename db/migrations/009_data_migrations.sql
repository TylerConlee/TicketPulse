-- +goose Up
-- Records one-time data conversions that run in Go after the schema migrations,
-- such as moving alert timestamps from the server's local time to UTC.
CREATE TABLE IF NOT EXISTS data_migrations (
    name TEXT PRIMARY KEY,
    applied_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    detail TEXT
);

-- +goose Down
DROP TABLE IF EXISTS data_migrations;
