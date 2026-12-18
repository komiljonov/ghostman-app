# Changelog

Every release has a section `## <version> — YYYY-MM-DD`; its text becomes the
release notes shown in the app (markdown, no HTML). Changes collect under
`## Unreleased` as they land; `task new_release` turns that section into the
version's (with today's date) when the version has none yet, and refuses when
both are missing or empty.

## Unreleased

## 1.0.4 — 2026-12-18

- Windows installer: a setup wizard with Start menu and desktop shortcuts and an uninstaller. Updates keep working as before.
- Settings → About shows whether this copy is installed or portable (Windows).
- Responses: **Decode \u** next to Wrap shows `\u0422\u0435…`-style escapes in JSON as the real characters ("Те…") in the Pretty view. On by default; Raw still shows the body exactly as received.

## 1.0.3 — 2026-12-08

- **jq filter suggestions**: the filter field suggests jq functions and the keys your response really has at that spot,
  also inside `select(…)`, `map(…)` and `{…}`. Tab completes, Ctrl+Space shows everything, Enter applies the filter.
- jq filter brackets are colored in pairs, the pair at the cursor is highlighted, and a wrong bracket is marked red.
- Fixed: the help texts under the Auth fields (request Auth tab and folder settings) were drawn at the right edge of the
  window, over other controls.
- History: environment names and the "agent" tag are no longer cut off while the row has room, and the text is larger.
- Small text is larger across the app (method badges, hints, tooltips, menu shortcuts, counters).
- Tunnels: the list of captured requests shows the content type and time in full instead of cutting them off.
- A newly opened tab scrolls into view when the tab bar is full.
- Settings opens at the top instead of scrolled down to the server URL.
- Layout fixes: "Empty folder" rows in the tree, long URLs in history details, drag handles in the environment table,
  spacing in the request's Settings tab, the empty Examples tab.

## 1.0.2 — 2026-12-05

- **Agent access**: a local MCP server so code agents can browse, edit and send requests (Settings → Agent access).
  Off by default; it listens on 127.0.0.1 only and needs a token. While it runs, an "MCP" badge shows in the top bar,
  and history marks the requests an agent sent with an "agent" tag.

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
