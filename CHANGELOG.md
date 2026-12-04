# Changelog

Every release has a section `## <version> — YYYY-MM-DD`; its text becomes the
release notes shown in the app (markdown, no HTML). Changes collect under
`## Unreleased` as they land; `task new_release` turns that section into the
version's (with today's date) when the version has none yet, and refuses when
both are missing or empty.

## Unreleased

## 1.0.1 — 2026-12-04

- **Request timeouts**: set a default in Settings, or override it per folder or request
  (Settings tab / folder Settings…). The limit covers the whole send, redirects included,
  and a timed-out request says which limit it hit and where it was set.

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
