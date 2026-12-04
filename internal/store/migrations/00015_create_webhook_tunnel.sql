-- +goose Up
-- Tunnels (webhook endpoints in "live" mode): this machine's forwarding config.
-- LOCAL by design — the target is a localhost of THIS machine, and pause is a
-- temporary, per-machine switch (the endpoint's mode itself is synced).
CREATE TABLE webhook_tunnel (
    endpoint_id TEXT NOT NULL PRIMARY KEY,
    target_url TEXT NOT NULL DEFAULT '',
    append_path INTEGER NOT NULL DEFAULT 1,
    fallback_on_local_failure INTEGER NOT NULL DEFAULT 0,
    paused INTEGER NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE webhook_tunnel;
