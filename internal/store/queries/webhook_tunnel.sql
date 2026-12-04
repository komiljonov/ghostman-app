-- name: GetWebhookTunnel :one
SELECT * FROM webhook_tunnel WHERE endpoint_id = ?;

-- name: ListWebhookTunnels :many
SELECT * FROM webhook_tunnel ORDER BY endpoint_id;

-- name: UpsertWebhookTunnel :exec
INSERT INTO webhook_tunnel (endpoint_id, target_url, append_path, fallback_on_local_failure, paused)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (endpoint_id) DO UPDATE SET
    target_url = excluded.target_url,
    append_path = excluded.append_path,
    fallback_on_local_failure = excluded.fallback_on_local_failure,
    paused = excluded.paused;

-- name: SetAllWebhookTunnelsPaused :exec
UPDATE webhook_tunnel SET paused = ?;

-- name: DeleteWebhookTunnel :exec
DELETE FROM webhook_tunnel WHERE endpoint_id = ?;
