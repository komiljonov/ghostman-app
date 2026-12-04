# Changelog

Every release has a section `## <version> — YYYY-MM-DD`; its text becomes the
release notes shown in the app (markdown, no HTML). `task new_release` refuses
a version without one.

## 1.0.0 — 2026-12-04

The first versioned release of the Ghostman desktop app.

- **Requests**: folders and requests synced with your team, editor groups with split views,
  autosave, `{{variables}}` with local-only secrets, generated variables (`{{$uuid}}`, `{{$now}}` …),
  auth (bearer, basic, API key, JWT signed at send time), cascading follow-redirects and proxies.
- **Responses**: pretty JSON with folding and search, jq filter, HTML / image / audio / video preview,
  per-hop timing, saved response examples.
- **Scripts**: sandboxed pre-request and post-response JavaScript with the `gm` API.
- **Tunnels**: capture webhooks, or forward them live to a local server with latency and timing details.
- **Import**: Postman collections and environments, OpenAPI 3 and Swagger 2 (scripts translated to `gm`).
- **Code snippets**: curl, fetch, Python requests, Go.
- **History**: every send kept on this machine.
- **Updates**: the app checks for new versions and updates itself (signed releases).
