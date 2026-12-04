-- +goose Up
-- Who made a send: "user" (the app's own Send) or "agent" (the local MCP
-- server, agent_tools.go). The History list tags agent rows.
ALTER TABLE history ADD COLUMN source TEXT NOT NULL DEFAULT 'user';

-- +goose Down
ALTER TABLE history DROP COLUMN source;
