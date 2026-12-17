# Ghostman desktop app

Ghostman is a lightweight, fast API client (Postman alternative). This repo is the
Wails desktop app only. The Go server lives in a separate repo (`../ghostman`).

## Architecture: online-only client

Online-only client. Server API (Go, REST, /api/v1) is the source of truth for
teams/projects/folders/requests/environments. SQLite holds ONLY local-only data: session
token, secret variable values, active environment, response history, UI state. No server
data is cached locally in v1.

Server URL: compiled-in default (localhost:8080 in dev builds), user-overridable via the
settings table (key server_url). Never .env for shipped behavior. The default lives in
`main.defaultServerURL`; `task build` links in the production server
`https://api.ghostman.uz` (`PROD_SERVER_URL` in Taskfile.yml, via `-ldflags -X
main.defaultServerURL=...`); `task build SERVER_URL=https://...` overrides it. A bare
`wails build` keeps localhost — release builds go through `task build`.

## Fixed decisions (do not revisit without the owner)

- **Wails v2** (NOT v3) + **Go 1.25+**. Frontend: **SolidJS + TypeScript + Vite**. No React, no Next.js.
- **Local storage:** SQLite via `modernc.org/sqlite` (pure Go, no CGO — must build on Windows
  and Linux without a C toolchain). **goose** migrations, plain SQL, embedded via `embed.FS`,
  run on app startup.
- **sqlc** for queries (engine `sqlite`), schema derived from the migrations dir. **No ORM.**
- **All app logic lives in Go** (`internal/...`): request engine, storage, server client.
  The frontend is a thin view layer — it calls Wails-bound Go methods and renders.
  **No business logic in TS.** One owner-approved exception: cascading per-node settings are
  resolved in TS (`src/settingsResolver.ts`), purely over the already-fetched tree, so labels
  re-resolve live without bridge calls; Go only stores/forwards the values.
- **Heavy data stays on the Go side:** responses are stored in Go/SQLite; the frontend
  receives only what it renders. Never pass multi-MB payloads across the Wails bridge by
  default (response bodies are truncated to 256 KB before crossing it).
- **Solid conventions:** never destructure props; use `<For>`/`<Show>`; components live in
  `frontend/src/components/`, one per file. Solid signals only — no external state lib.
- `log/slog` for Go logging. **go-task** (`Taskfile.yml`) for commands. Everything must work
  identically on Windows and Linux.
- Domain features (teams, projects, folders, environments, tabs) are **not designed into
  client code yet** — do not invent them beyond what exists.
- **Errors reaching the UI are human messages**, never raw JSON or Go error dumps. Expected
  failures (server errors, unreachable server, invalid input) are returned as a typed
  `Problem{kind,status,code,message}` inside the bound method's result — not as a rejected
  promise, because the Wails runtime flattens rejected values to `Error(string)`.
  Server-backed bound methods return `{data, error}` (one concrete result type per shape —
  Wails v2 cannot bind generics); a 401 re-checks the session so the UI drops to login.
- **Server data is never patched locally:** after a successful mutation the UI re-fetches
  the affected list/view from the server. Server-shaped structs keep the server's
  snake_case JSON names end to end.
- **Never log credentials**: no passwords, tokens or Authorization headers in slog output.
- **Proxy passwords never reach the server** either: local SQLite `proxy_passwords` only (the server
  knows a proxy's username at most); never logged, never in history.
- **Secret variable values never reach the server** (the product's security promise). They
  live only in local SQLite (`secret_values`, keyed by environment id + variable KEY). All
  variable writes go through `internal/envs`, which re-reads the variable's type from the
  server before writing a value and routes secrets to local storage; `api.UpdateVariable`
  also refuses a value together with type secret, and `api.NewVariable` has no value field.
  Never log secret values; logs keep the unresolved `{{template}}` URL. Exception, on purpose:
  local history rows also store the RESOLVED request (secrets included) — local only, never
  synced, documented in README "History and secrets".

## UI layout (the standard — new features must fit into it)

Postman-style shell, logged in:

- **Top bar**, left to right: "Ghostman" · **Team switcher** (my teams with owner badge and
  member count, "+ New team", "Team settings") · **Project switcher** (accessible projects of
  the current team in sort order, "+ New project", "Project settings") · refresh (↻) · on the
  right the **env switcher** and then the **profile badge** (initials) whose menu holds user
  name/email, Invitations (count badge), History, Import… (OpenAPI / Swagger / Postman), Settings (server URL modal), Log out.
- **Left sidebar**: the current project's folders/requests tree (`ProjectTree`) and, docked
  below it, the **bottom area** (`SidebarPanels`, rules `src/sidebarPanels.ts`, unit tested): a stack of
  collapsible section bars in a FIXED order — **Webhooks**, then **Proxies** (see both). Each bar: chevron ·
  name · count · "+", one row tall, independently collapsible. With none expanded the area is just the bars;
  with any expanded it has the stored height (one drag divider on its top edge sizes the whole area against
  the tree: area ≥ 120 px, tree ≥ 160 px, double-click → 30 %) and the expanded sections split it equally.
  State per project, local: `ui_sidebar_panels_<project_id>` = {webhooks, proxies, fraction}
  (`GetSidebarPanels` / `SetSidebarPanels`; the older webhook-only `ui_webhooks_panel_<project_id>` is read as
  the fallback). Never teams, invitations or other navigation. The tree is built client-side (`src/tree.ts`, unit
  tested) from ONE ListFolders + ONE ListRequests call and rebuilt after every mutation;
  rows are keyed by id and expansion is per-node state (persisted locally under
  `ui_tree_state_<project_id>`), so expand/collapse never rebuilds the tree. Row actions live
  in the shared context menu (⋯ or right-click); "+" at the top creates at the project root.
  Rows: indent 16 px per level · chevron + folder icon (folders) or the method badge in the
  same 36 px column (requests) · name, so names align per depth.
  **Examples under requests** (`TreeExampleItem`; cache `src/exampleCache.ts` via `examplesStore`, unit tested
  in `treeExamples.test.ts`): a request with `example_count` > 0 (in the request LIST) gets a chevron at the
  row's RIGHT end, before ⋯ (the lead column is the badge's — a request without examples looks the same).
  Expanded (state in `ui_tree_state_<project_id>` with the folders; `staleExpanded` drops requests that are
  gone or have no examples), its examples follow as leaf rows: example icon · name · status chip. Summaries are
  LAZY: one ListExamples on the first expand, cached; dropped when a newer count disagrees (every tree load
  seeds the counts), re-fetched after a change here (`examplesChangedFor`: save dialog, tree rename / delete;
  the sub-tab's own list fetches update it too) and on ↻ / window focus (`refreshExampleLists`: re-fetched while the old rows stay shown). Click /
  Enter → the request's tab on Examples with that example open (`tabs.openExample`); menu Open · Rename
  (inline, Ctrl+E) · Delete (confirm, Del). Example rows are `li.tree-example`, NOT `li.tree-item`: DnD reads
  only tree-items, and a press starts a drag only on a node's OWN row (`dragSourceOf`), so examples are never
  dragged nor drop targets and "after a request" lands below its examples.
  The sidebar is **resizable**: a handle on its right edge (180 px to half the window,
  double-click → 260 px) rewrites only the `--sidebar-width` CSS variable while dragging
  (no re-render) and saves once on release (`ui_sidebar_width`, bound `SetSidebarWidth`;
  `GetUIPrefs` on startup, `src/uiPrefs.ts`).
- **Tree selection & keys** (`src/treeNav.ts`, unit tested): click selects, and the selection
  follows the active request tab (a selected example row of that request stays selected). With the
  tree focused: Up/Down move, Right expands/enters (folders, requests with examples), Left
  collapses/goes to the parent, Enter opens (a request, an example; toggles a folder), Home/End, Shift+F10
  opens the row menu; **Ctrl+E** inline rename, **Del** delete (existing confirm), **Ctrl+D**
  duplicate (requests only; no-op on folders). Never while the rename input, any input or
  editor has focus, or a modal is open (`canUseTreeKeys`).
- **Tree drag-and-drop** (rules: `src/treeDnd.ts`, unit tested; pointer wiring:
  `src/treeDrag.ts`): a press becomes a drag after 5 px (clicks and context menus unaffected).
  Folder row: top 25% before · bottom 25% after (collapsed only) · else INTO (at the end);
  request row: top/bottom half before/after; below the last row → end of the root. Inserts
  land among the dragged kind's siblings (folders first, then requests). A folder never drops
  into itself or its subtree (no indicator, no-drop cursor; the server's 400 is still shown).
  Ghost follows the cursor, insertion line / folder highlight, a collapsed folder opens after
  700 ms of hovering, the sidebar auto-scrolls near its edges, Escape cancels. A drop is one
  bound Go call, `PlaceNode` (`api.Place`: move if the parent changes, then reorder the
  target's full sibling list if an insert position was chosen), then the usual re-fetch.
  The tree's menu keeps "Move to…" (a parent change); there are no Move up / down entries any more.
- **Duplicate request** is one bound Go call, `DuplicateRequest` (`api.DuplicateRequest`):
  get → create "<name> copy" in the same folder → patch method/url/headers/params/body; if a
  step after the create fails, the half-made copy is deleted and one error is returned. The UI
  then re-fetches the tree and selects + opens the copy (`src/treeActions.ts`).
- **New request / folder** ("+" at the root, or a folder's menu; `createAndOpen` in
  `src/treeActions.ts`): create → re-fetch the tree → select it → a REQUEST opens in the focused
  group's tab → inline rename starts (after the open, so the rename input keeps focus).
- **Context menu**: one component, `ContextMenu.tsx`, for tree rows and tabs. Its top-left
  corner sits at the pointer and it flips per axis at the window's right/bottom edge so a
  corner stays on the cursor (`src/menuPosition.ts`, unit tested); compact (13 px, icon +
  label + right-aligned shortcut hint, separators, 160–240 px). It owns the keyboard while
  open (Up/Down/Enter/Escape; key events stop there — Solid delegation would otherwise
  bubble them out of the Portal into the owner, e.g. the tree).
- **Env switcher** (top bar, right side, left of the profile badge): "No environment", the
  project's environments (a pencil on each opens it in an env tab), "Manage environments…"
  (opens the environments list tab). The active environment is per project
  (`active_env_<project_id>`), validated on load.
- **Main pane**: the **tabs** by default, or Team settings / Project settings / Invitations
  when opened. Empty state without tabs. Tabs are typed (`src/tabModel.ts`):
  `request` (method | URL (stretches) | `</>` code snippet | Send / Cancel in one fixed slot at the far right;
  Params | Headers | Body | Auth | Scripts | Settings | History with the save status at the row's right end; response below a
  draggable divider), `env` (that environment's variables table), `env_list`
  (create / rename / reorder / delete environments), `history` (see History), `webhook` (see
  Webhooks) and `proxy` (see Proxies). There is no separate environments page. Retired kinds (`proxy_list`)
  are not tab keys any more: a stored layout naming one is repaired on restore (dropped like an unknown key,
  emptied groups collapse) and written back once.
- **Editor groups** (VS Code style; pure rules in `src/layoutTree.ts` and `src/dropZone.ts`,
  both unit tested): the main pane is a split tree — `SplitNode{direction, children, sizes}` /
  `GroupNode{tabs, activeTabId}`. Every tab is in exactly one group; exactly one group is
  focused (it receives opens from the tree, shortcuts and Ctrl+Tab). Each op normalizes the
  tree: an emptied group is removed, a single-child split collapses, a same-direction child is
  flattened, and the freed space goes to the siblings in proportion. Groups and sashes are FLAT,
  absolutely positioned siblings (`layoutRects`), keyed by id, so a split, move or collapse never
  remounts another group's editors. **Sashes** (`GroupSash.tsx`): minimum 200×120 px per group
  (clamped while dragging; `fitTo` lifts a group below the minimum for the current window,
  display-only, never saved); double-click → equal sizes. **Tab drag & drop**
  (`EditorGroups.tsx`): a press becomes a drag after 5 px; rects are captured at drag start and
  hit-tested once per frame. Over a tab bar → insertion line (reorder, or move at that index);
  over a group's content → 5 zones (outer 33 % of each side splits there, the centre appends +
  activates), previewed by ONE overlay that fades in (150 ms) and animates between zones. No-ops
  give no preview: own centre, onto itself, a group's sole tab on its own edge (the same
  layout). Escape or a drop outside any target cancels. New groups grow in from their side and
  sizes animate (200 ms); off under `prefers-reduced-motion`. The grow-in clip exists ONLY while a group
  grows in (`group-growing`, removed after the animation): a resting `clip-path` would clip the editors'
  floating tooltips (var hover, completion) at the group's edges. Tab menu: Close / Close Others /
  Close All (this group), Split Right / Split Down, Move to Group N.
- **Tabs and layout persistence** (`src/layoutPersistence.ts`, `layout.go`): per user + project,
  versioned JSON (`ui_layout_<user_id>_<project_id>`, `GetLayout`/`SetLayout`, version 1, ≤256 KB),
  saved 300 ms after a change and flushed on quit/project switch. On restore the JSON is
  validated (`parseLayout`: unknown version or corrupt → one fresh group; duplicate tabs → first
  wins; sizes repaired) and gone targets are dropped silently (rewritten once). The old
  `ui_tabs_<project_id>` list is migrated into one group. `SetLayout` also frees the Go-side
  bodies of request tabs no longer open. Tree renames/deletes relabel/close request tabs;
  environment renames/deletes relabel/close env tabs. Middle-click or × closes; tabs close one
  at a time through the normal close, so each flushes its pending save.
- **Shortcuts** (one action table, `shortcutAction` in `src/tabModel.ts`): Ctrl/Cmd+Enter sends,
  Ctrl+Tab / Ctrl+Shift+Tab cycle the FOCUSED group's tabs in bar order (wrapping), Ctrl/Cmd+W
  closes its active tab, Ctrl/Cmd+\ splits it right (no-op on a group's sole tab), Ctrl/Cmd+1..9
  focuses group N (reading order). Two entry points, both calling `shortcuts.runShortcut()`: one window keydown handler
  (bubble phase, skips events CodeMirror already handled) and a `Prec.highest` CodeMirror
  keymap. Both `preventDefault`, which is enough for WebView2: Ctrl+W never closes or blanks
  the window (verified with real OS keystrokes in `wails dev` and a built exe), so no Wails
  accelerator is needed. Ignored with a modal open or outside the tabs pane; Send is also
  ignored on env tabs or while that tab is sending — no queueing; Ctrl+W with no tabs is a no-op.
- **Bulk edit** (format: `src/bulkEdit.ts`, round-trip tested): Params, Headers and form fields
  are `KeyValueEditor`s — the table or ONE multi-line editor from the shared factory ({{var}}
  highlight / hover / completion), switched by a fixed-width, right-aligned toggle in a bar
  that exists in both views. Postman format: `key:value` per line, value = everything after
  the FIRST colon verbatim (JSON blobs survive), `//key:value` = disabled, no colon = empty
  value, blank lines ignored, key trimmed / value not. The rows stay the only data: every
  edit is parsed straight back into rows (same autosave); outside changes (URL bar) rewrite
  the text only when it no longer means the rows (`textMeansRows`). The view is a GLOBAL
  preference per kind (settings `ui_bulk_mode_params|headers|form`, `SetBulkMode`, `GetUIPrefs`).
  **Ctrl/Cmd+/** (bulk editors ONLY; `toggleBulkLines` in `src/codemirror.ts`, test matrix in
  `bulkToggle.test.ts`) toggles the `//` disable prefix = the rows' enable checkbox: cursor line
  or every touched line, one direction for all (any enabled → prefix those; else remove `//`
  and one space), blank lines skipped, selection mapped, `//` inserted before the key (column 0
  unless indented) so it is an exact inverse. NOT CodeMirror's toggleComment: it would
  double-prefix an already-disabled line, which the grammar reads as a key starting with `//`.
  One Mod-/ binding in the shared factory (above basicSetup's): gated by the `bulkEditor` facet
  and a closed completion popup; everywhere else (raw body, URL bar, cells, auth) it is
  swallowed as a no-op. Disabled lines are dimmed (`.cm-bulk-disabled`).
- **Form-data (multipart) bodies** (body type `multipart`, label "Form-data"; Go: `api.MultipartField` /
  `NormalizeParts` in `internal/api/request_model.go`, `internal/engine/multipart.go`, bound `request_files.go`;
  UI: `MultipartEditor`, `MultipartTable`, `FileCell`, rules in `src/multipart.ts` (unit tested), local state
  `src/requestFiles.ts`). The draft keeps the urlencoded rows (`fields`) and the form-data rows (`parts`)
  APART, so switching type loses neither; the wire format is the server's (`fields` with `kind` text | file;
  `RequestBody.UnmarshalJSON` reads both shapes). Rows: enabled · key · Type (Text | File select) · value ·
  ×; a row keeps its value AND file name while its kind toggles (only the current kind is stored). Text values
  are VarCells ({{vars}}). **Files follow the secrets pattern**: the synced row carries `file_name` (display
  only); the PATH lives in local SQLite `request_files` (request id + field key, migration 00011) and the bytes
  are read from disk at send — neither ever reaches the server or the log. Choose (`ChooseRequestFile`: native
  open dialog behind `openDialog`) stores the path and the UI sets `file_name` (the autosave PATCHes it);
  clear (×) removes both; removing a file row forgets its path; a key edit moves the path only when safe
  (`movesFile`: the row alone owns the old key and no other file row holds the new one — Go's
  `RenameRequestFileKey` also never overwrites a stored path); duplicate FILE keys block choosing (hint);
  duplicate text keys are fine. Duplicate request copies the local paths. Cell states (`fileState`): chosen
  (name · size · Change… · ×, full path as tooltip) · missing (chosen here, gone from disk) / elsewhere (named,
  but no path on this machine — a teammate's or a copy) both AMBER with Choose… · empty ("Choose file…").
  Local state is re-read on mount, after every multipart send and on window focus. **Bulk view** (the `form`
  preference): text rows edit as usual; file rows are READ-ONLY — listed `key: [file] name` above the editor,
  never parsed from text (`mergeTextRows` replaces text rows in their slots, file rows stay put). **Send**
  (`engine.bodyPayload`): before anything goes out every enabled file is checked (stat, type sniffed from the
  first 512 bytes — `http.DetectContentType`, else octet-stream) and a problem aborts with a message naming the
  field: "file for field 'avatar' not found: avatar.png" / "… is not on this machine: … — choose it again" /
  "no file chosen for field …". The body is SEGMENTS (multipart.Writer framing bytes + files by path), so its
  exact Content-Length is known and files are STREAMED (never buffered; 50 MB test asserts allocations) and
  re-opened by `GetBody` for 307/308. Content-Type `multipart/form-data; boundary=…` unless the user set one
  (user wins). Disabled / keyless rows skipped. History: template "key: value" / "key: [file name]", resolved
  "key: [file name, N bytes]" — never the bytes or the path. Scripts read it as those lines.
  **Verification hook**: `dialog_dev.go` (build tag `devdialog`, never shipped) answers the open dialog with the
  path written in the file named by `GHOSTMAN_DEV_PICK`, so a headless driver can run the real choose flow.
- **Format JSON** in the raw body (Go: `internal/jsonfmt`, bound `FormatJSONBody`; editor side:
  `src/bodyFormat.ts` + `formatTransaction` / `bodyFormatter` in `src/codemirror.ts`, both tested).
  Alt+Shift+F (Option+Shift+F on macOS, as in VS Code) in the raw body editor, or the **Format** button at the right end of the body
  toolbar (always present; disabled with a reason unless raw + a content type containing "json"
  + a non-blank body). Go masks every `{{token}}` OUTSIDE string literals (a string-aware scanner,
  the `engine.FindTokens` grammar; values, array items and object keys) with a JSON string
  placeholder whose prefix provably occurs nowhere in the input, runs `json.Indent` (2 spaces —
  re-indents without decoding, so numbers, key order, duplicate keys and escapes stay as
  written), restores the tokens verbatim and keeps the input's trailing whitespace. Tokens inside
  strings are already JSON and untouched. The editor applies the result as whitespace-only
  changes in ONE transaction (`isolateHistory`: one Ctrl+Z restores the exact text; the cursor
  maps through). Invalid JSON changes nothing: a muted one-line hint left of the button
  ("can't format: line L, col C: …", full text in its tooltip) until the next edit. The key is a
  swallowed no-op without a formatter (non-JSON body, bulk editors) or with the completion popup
  open; single-line editors don't bind it.
- **URL ↔ Params** (`src/urlParams.ts` is the spec, with its test table): `url` stores only the
  base (before "?"); `query_params` is the one source of truth for the query. The URL input
  shows base + enabled keyed rows as `k=v&…` (empty value → `k=`; no "?" without any). Typing
  in it re-derives pairs (split on "&", then the first "="; verbatim, no percent-coding —
  Go encodes at send time) and reconciles them IN ORDER into the enabled keyed rows (update
  in place, append extras, delete missing); disabled and keyless rows are never touched.
  Params-tab edits rewrite the URL input via an annotated CodeMirror transaction (not echoed
  to onChange, not in undo history), and only when its text does not already mean the same
  (`sameMeaning`), so typing is never rewritten. A legacy `url` with a query has its pairs
  moved into the rows on load (persisted with the next edit, never on open).
  **Path variables are retired** (`{{vars}}` are the one variable system): a `:id` segment is plain text. Values
  are inserted as typed, in the path too — no path-escaping (README: URL-encode path values yourself or in the
  variable value). **One-time sweep** (`path_sweep.go`, rules `internal/pathsweep`, both tested): inside every
  workspace load / project switch (`workspaceCall`, BEFORE the UI fetches the tree or restores tabs), once per
  project (settings `path_vars_swept_<project_id>`), each request URL with `:key` segments (exact
  `:[A-Za-z_][A-Za-z0-9_]*`, path only) is PATCHed (url only): the segment becomes its cached row value when
  non-empty (`{{product_id}}` → `{{product_id}}`, `123` → `123`), else `{{key}}`. The server dropped
  `path_params`; the cache is this machine's history (`req_path_params_json`, migration 00014 — no longer
  written; `CachedPathParams`, newest per request). 404 / 403 → skipped; any other failure leaves the project
  unmarked (retried next load; the rewrite is idempotent).
- **Autosave is the save model** (no dirty tabs, no Save button): 600 ms debounce per tab,
  one PATCH with only the changed fields (built in Go: `api.BuildRequestPatch`, which drops
  keyless rows), one save in flight per tab with last write winning, flushed on tab
  close/switch, project switch, Send, and window close (Go's OnBeforeClose asks the UI to
  flush, then `ConfirmQuit`). Status (`SaveIndicator`): dot + muted "Saved", amber
  "Saving…", red "Not saved — retry" (click retries; the tab also shows a red dot). A failed
  save keeps the edits.
- **Sending** happens in Go (`internal/engine`): enabled rows only, query params appended to
  any query already in the URL, raw/form body with its Content-Type unless a header sets one,
  JSON responses pretty-printed in Go (`rawBody` carries the original, only then), 256 KB cap,
  cancellable per request. Response state is per tab and never persisted.
  **Redirects are followed by the engine itself** (`internal/engine/redirect.go`; the
  http.Client never auto-follows), mirroring net/http exactly: 301/302/303 → GET without body
  (dropped for good), 307/308 keep method + body, relative Locations resolved, Authorization /
  Cookie & co. dropped once the chain leaves the initial host for a non-subdomain, body headers
  dropped with the body, custom Host only on relative redirects, Referer set (not https→http),
  at most 10 requests ("stopped after 10 redirects", the chain kept). One deadline covers the
  whole chain. **Follow redirects is a cascading setting**: requests and folders store
  `follow_redirects` = inherit | global | on | off **on the server** (shared with the team, in
  the list + GET payloads); the global value is local (Settings modal, settings key
  `follow_redirects_default`, default on; `src/redirectDefault.ts`). **Resolver**
  (`src/settingsResolver.ts`, setting-agnostic, the mechanism for future auth/proxy settings):
  on/off at a level → that value from that node; `global` → the global value and the walk
  STOPS; `inherit` → next ancestor folder; past the root → global. It runs over the **tree
  store** (`src/treeStore.ts`: ProjectTree publishes every fetched tree), so open tabs
  re-resolve on a folder change, a move or a global toggle with no extra calls. UI: the
  request's **Settings sub-tab** (Params | Headers | Body | Settings) and a folder's
  **Settings…** (context menu → modal), both with "Inherit from parent — currently: on (from
  folder ‘X’ / global)" · "Use global setting — currently: …" · Always · Never; a dot on the
  sub-tab when the value is not inherit. Saving PATCHes the node (bound
  `SetRequestFollowRedirects` / `SetFolderFollowRedirects`, values validated in Go), then the
  tree is re-fetched. TS passes the resolved boolean to `SendRequest`. Off → the 3xx is the
  response. **One-time migration**: old local `request_settings` rows (Always→on, Never→off)
  are pushed by `MigrateLegacyRequestSettings` on the first logged-in load — ONE attempt, no
  retries: 404/403 rows are skipped, any other failure is shown as a dismissible banner, and the
  table is dropped either way. Server/app version mismatches are not handled in the client: the
  error is shown, and the fix is updating the server or the app. **Per-hop timing** (`internal/engine/trace.go`, httptrace): every hop records
  dns / connect (TLS folded in) / wait (TTFB) / download / total ms, connection reuse and remote
  address; a phase that did not happen is null (never 0); a failed hop names the phase it died
  in. `Response.Hops` and `SendResult.Hops` (also on failure, via `engine.SendError`) carry
  them; local secret values are masked (`••••`) in hop URLs. History still stores the total.
  The engine also
  keeps the **full body** (`engine.Response.Full`, `json:"-"`, capped at 20 MB, `FullCapped`)
  Go-side only: `responses.go` holds it per request tab for the ACTIVE response (replaced by
  the next send — only if that send is still current —, dropped on a failed send, on tab close
  via `ReleaseResponse`, when `SetTabs` no longer lists the tab, on controller dispose and on
  logout). It never crosses the bridge.
- **Response pane** (`ResponseView.tsx`, rules in `src/responseView.ts`): one toolbar row —
  Body | Headers left; right: Pretty | Raw | Preview, Wrap, search · collapse all · expand all ·
  save icons, then status · duration · size as one fixed cluster (in a narrow pane the cluster
  wraps to a second row — width-dependent, never mode-dependent). Pretty for formatted JSON
  (collapsible) or truncated JSON (flat text + "structure view unavailable" notice); **Preview for `text/html`**, rendered in an
  iframe with an **empty `sandbox`** (no scripts, opaque origin), `srcdoc` = the truncated
  body, `referrerpolicy=no-referrer`, white page in both themes (absolute URLs load, relative
  ones break — accepted). A new response resets the view (Preview for HTML, Pretty for JSON,
  else Raw); Wrap is global (`ui_response_wrap`). **Decode \u** (checkbox after Wrap, `DecodeToggle`, in the live pane,
  History, Examples and captures; global `ui_response_decode`, default on; `SetResponseDecode`): the PRETTY view shows
  `\uXXXX` escapes inside JSON strings as their characters (`src/jsonEscapes.ts`, tested — a deliberate display
  transform in TS like `jsonFold.ts`: the result is the same JSON, so folds / search / Copy All work on it; `"`, `\`,
  control / format / separator chars, private-use, lone surrogates and malformed escapes stay escaped; pairs → one
  char). Raw, Save and the stored body are never decoded; disabled with the reason outside Pretty.
  **Media responses** (Go `Response.media`: image / audio / video / pdf / binary — never sent as
  text): Pretty/Raw disabled ("Not a text response — see Preview"); Preview is enabled and the
  default and renders `MediaPreview` (shared with history): the tab's held full body streamed
  from `/response-media/{tab}?v=N` (a new version per response; 404 once released) for image /
  audio / video, a file card with Save for pdf / binary.
- **Response filter (jq)** (`internal/filter`: gojq; bound methods in `response_filter.go`; rules
  in `src/responseFilter.ts`, unit tested; one component `ResponseFilterBar` for the live pane
  and the history detail). Its own row under the response toolbar, ALWAYS present, disabled
  ("JSON responses only") for anything else; a one-line hint row below it (note / quiet error /
  nothing) keeps the height fixed. Go runs the query over the FULL held body (tab: the active
  response; history: the stored body), parsed ONCE (`parsedDoc`: per tab on the held body, so a
  new send invalidates it; one history entry cached incl. its row) and warmed in the background
  when the input gets focus (`WarmResponseFilter` / `WarmHistoryFilter`); 1 s timeout ("filter
  timed out"); no output → "no matches", one → that value (a string as plain text), several →
  a JSON array; pretty (jq key order), the display copy capped so its JSON-ENCODED size is
  ≤ 256 KB (+ note "N results · X of Y"). Copy / Save filtered use the whole result Go-side
  (`CopyFilteredResult` via the runtime clipboard, `SaveFilteredResponseToFile`, history
  variants). UI: 300 ms debounce, Enter now, stale answers dropped (`createFilterRunner`); an
  error keeps the last good result (muted italic hint, never alarming); ✕ / Esc shows the full
  body instantly and KEEPS the query (Enter or editing re-applies); the result replaces the
  body in Pretty/Raw (collapse + search work in it); the save icon offers Full body | Filtered
  result while a result shows. The query is `response_filter` on the request (server, synced,
  literal — no {{vars}}), saved by the autosave; a new response auto-applies a saved filter
  (`shouldAutoApply`); the history detail starts empty. The ? popover holds 6 examples (click to use) and links to the
  jq manual / tutorial (`FILTER_DOCS`, opened with the runtime's `BrowserOpenURL`).
  **The field** is a one-line CodeMirror editor (`src/filterEditor.ts`, lazy; plain input until loaded) with rainbow
  brackets (`src/rainbow.ts`, tested; `--bracket-1..5` by depth, pair at the cursor highlighted, a wrong closer red;
  typing a closer steps over one that already closes). **Completion** is decided in Go (`filter.Complete`,
  `internal/filter/complete.go` + the function list `functions.go`, checked against gojq's builtins; bound
  `CompleteResponseFilter` / `…HistoryFilter` / `…CaptureFilter` with the text left of the cursor): a scanner works out
  what "." is there (pipes, `as`, if … end, `{…}`, `\( )`, per-item arguments of map / sort_by / with_entries …), runs
  that context on the parsed body (300 ms, first 200 outputs) and returns its keys with a value preview; arrays offer
  `[]`, `[0]`, `[].key`; keys that are no identifier are inserted quoted. Tab completes (first or picked); Enter applies
  the filter unless an option was picked with the arrows; Ctrl+Space shows all; Esc closes the popup, then ✕.
- **Timing panel** (`TimingPanel.tsx`, model in `src/timingModel.ts`): the toolbar's duration is
  the trigger (dotted underline; disabled without hops, also enabled after a failed send). One
  section per hop — status · method · URL · total, a stacked bar in the phase tokens
  (`--phase-dns/connect/wait/download`) and a phase table ("reused" for DNS/connect on a reused
  connection, "—" for a phase that did not happen, the failed phase in red with the error);
  a single hop has no numbering, a chain shows ①②… and "N hops · total" (sticky footer). Per
  tab, reset by every send.
- **Response body viewer** (`src/responseViewer.ts`, `ResponseBody.tsx`): a read-only CodeMirror
  6 view for Pretty and Raw (viewport rendering — smooth at 256 KB; native selection; keyboard
  scrolling). Pretty JSON folds: gutter ▾/▸, collapsed nodes read `{…} 12 keys` / `[…] 48 items`
  (`src/jsonFold.ts`: fold range = after the opening bracket through the closing one; Collapse
  All = the root's children, depth 1). Fold state is per tab (`responseFolds`), reset by a new
  response. **Search** (`src/responseSearch.ts`): plain text, case-insensitive by default (Aa),
  bar docked above the body, counter, Enter/Shift+Enter/▲▼ wrap, Escape closes and clears; all
  offsets found in one pass, but only matches in the visible ranges are decorated. Matches and
  the counter always cover the FULL text, collapsed or not (folding keeps the text in the
  document); a jump to a hidden match unfolds exactly the folds covering it (its collapsed
  ancestors, `jsonFold.revealEffects`) in the same transaction that scrolls to it. Typing never
  expands anything (current = first unhidden match, else "–/N" until Enter); closing search
  keeps whatever expansion navigation produced. The open search (query, Aa, selected match) is kept per tab
  (`responseSearch`, like `responseFolds`) and restored when the body mounts again — switching tabs
  or Preview ↔ Pretty/Raw keeps it; closing it clears it. **Ctrl/Cmd+F rule** (`responseFindTarget`): the request body
  editor keeps CodeMirror's own search (it handles the key first); with focus in the response
  pane, or the pointer over it while no other editable has focus, Ctrl+F opens this search.
  **Right-click**: body → Copy (needs a selection) / Copy All (text as displayed) / Search in
  response (prefilled); headers → Copy value / Copy "Key: value" / Copy All headers; none in
  Preview. Clipboard via the Wails runtime (`ClipboardSetText`).
- **Saved response examples** (server `request_examples`; Go: `api` client in `internal/api/examples.go`, bound
  `examples.go`; UI: `ExamplesPanel` / `ExampleView` / `ExampleEditor` / `SaveExampleDialog`, rules in
  `src/examplesModel.ts` (save flow + edit autosave wiring, unit tested), counts in `src/examplesStore.ts`).
  Named example responses on a request, SHARED with the team: name, status, headers (rows), content_type,
  body (raw bytes; `[]byte` = base64 on the wire, 1 MB cap). **Save as example**: response toolbar icon (after
  Save, disabled-not-hidden until a response exists) and the history detail's button (needs the original
  request: disabled with the reason otherwise) → `SaveExampleDialog`: `PrepareExample(source)` (Go: default
  name "<status> response", or a REFUSAL — body over 1 MB, or itself cut at the 20 MB retention cap /
  history_max_response_bytes: "response too large for an example (1MB limit) — use Save to file"; never
  truncated) → name → `SaveExample(source, name)`: status + response headers (enabled rows) + Content-Type +
  the FULL body from the tab's Go-side retention (`heldBody` now keeps status + headers) or the stored history
  body. The dialog's one muted line: "Examples sync to your team — check the body for secrets before saving."
  — no scrubbing (false comfort). Success: toast (response pane) / inline confirmation (history) and the badge
  re-fetched (`examplesChangedFor`: badge, tree rows, open panels). From HISTORY also: the History tab's row menu
  and the request History sub-tab's rows (menu + hover button), all through `canSaveAsExample`
  (`historyModel.ts`): needs a response and the original request in the current project's tree, else
  disabled with the reason ("original request no longer exists"); the example attaches to that request. **Examples sub-tab** (after History; label "Examples (N)": `example_count`
  from GetRequest, then every list fetch): list name · status badge · type · size · updated, rows
  drag to reorder (`ReorderExamples`: the full new order), ⋯ / right-click Open · Edit · Rename (inline) ·
  Delete (confirm); re-fetched on mount, window focus and after a save elsewhere (`examplesTick`). Detail
  (open example + mode per tab: `TabState.exampleId/exampleMode`; sticky header ← Examples · status · name ·
  SaveIndicator · View | Edit): **View** = the response pane's rules (`responseView.ts`) over Go's preview of
  the example cached Go-side (`exampleCache`, ≤ 16): Pretty (folding) / Raw / Preview — HTML in the sandboxed
  iframe, image / audio / video streamed from `/example-media/{id}?v=updated_at` (history_media.go middleware;
  only cached + servable kinds), pdf / binary → `MediaPreview` file card; search / collapse / expand / save
  (`SaveExampleBodyToFile`). **Edit** = name, status (100–599; invalid → not saved, the saved one is sent),
  Content-Type, headers (`KeyValueEditor plain` — plain cells, no `{{var}}` machinery: a response has no vars),
  body in `PlainEditor` (JSON colors + Format / Alt+Shift+F via `FormatJSONBody` when the type is JSON; the
  body loads WHOLE via `GetExampleEditBody`, binary bodies aren't editable as text). Autosave 600 ms
  (`createExampleEditSaver` over `createAutosaver`); `UpdateExample(id, next)` diffs next against the cached
  last server state in Go and PATCHes only the changed fields (the body only when text and edited). Deleting
  the request deletes its examples (server). Teammates see changes on re-fetch as everywhere.
- **Code generation** (Go: `internal/codegen` — one `Target` per language: curl, fetch, Python requests, Go
  net/http; adding a language = one new file + one entry in `targets`, nothing else —, glue `codegen.go`; engine
  `engine.Prepare` / `PrepareTemplate` (`prepare.go`); UI `CodegenPanel`, rules `src/codegenModel.ts`, prefs
  `src/codegenStore.ts`, preview `src/snippetView.ts` — read-only CM, language support loaded on demand —, all
  tested). The snippet is the SEND pipeline up to, not including, execution: `sendTemplate` (draft + the UI's
  cascades via `tabs.sendOptions`: effective auth, follow redirects, scripts' folders, proxy) + `sendVars` (active
  env + local secrets) + `ResolveSpec` + `SignJWT` + `engine.Prepare` (the wire form with buildRequest's rules:
  auth row, user-wins, enabled keyed rows, query appended, implied Content-Type; `TestPrepareMatchesSend`).
  Scripts never run (no side effects): a request or folder with scripts gets the note "pre/post scripts are not
  represented". **Values**: Resolved (default; real values incl. secrets and a JWT signed now — `secrets` flags a
  secret / token actually inlined → "includes secret values") or Keep `{{variables}}` (`PrepareTemplate`: the URL
  as typed — it may not parse yet —, `KeepVarTokens` un-escapes `{{…}}` in the appended query / form body; JWT
  → `<signed at send time>`; file paths → placeholders). A JWT that can't be signed → placeholder + Send's own
  abort message as a warning. Timeout = the engine's (`--max-time` / `timeout=` / `AbortSignal.timeout` /
  `context.WithTimeout`); follow redirects off → `--max-redirs 0` / `allow_redirects=False` / `redirect:
  "manual"` / `CheckRedirect`; on → curl `-L`. Proxy: curl `-x scheme://host:port` only when the panel's box is
  ticked (never credentials); otherwise a comment + warning. **Escaping is per target and EXECUTED in tests**
  (`internal/codegen/roundtrip_test.go`: bash+curl, Python+requests (`GHOSTMAN_TEST_PYTHON`), `go run`, node —
  a missing tool skips): ', ", $, `, \, CR/LF, tab, unicode arrive byte-identical. curl: bodies in `--data-raw
  '…'`; a body with non-ASCII or a CR is PIPED (`printf '%s' … | curl --data-binary @-`) — Windows curl.exe
  reads arguments in the ANSI code page; a CR always takes `$'…'` (Git Bash drops it in single quotes); text
  form-data in `--form-string`, files `-F 'k=@"path"'`; an empty header `Name;`. One line = no newline character
  at all (`$'…'`, no comments): bash-compatible shells (Git Bash on Windows); a cmd.exe variant is a future
  target; non-ASCII header values / form-data text stay arguments (lossy with Windows curl.exe — documented in
  the panel hint). fetch: JSON string literals, headers as pairs when a name repeats; Python: bodies as UTF-8
  bytes, every form-data part in `files=`; Go: a complete program, imports computed. **UI**: the `</>` icon in
  the request's top row (left of Send) opens the panel: language · values · curl Multiline | One line · Proxy
  (-x) (curl-only controls disabled with the reason for other languages), "includes secret values", the
  preview, Go's warnings, Copy = exactly the preview. Every choice persists (settings `codegen_prefs`,
  `GetCodegenPrefs` / `SetCodegenPrefs`). **Copy as curl**: tree request menu + tab menu (an open tab = its
  current draft; else `GenerateCodeForRequest` = the saved request) with the persisted toggles, target forced
  to curl; History row menu + detail button = `HistoryCurl` from the AS-SENT record (values toggle n/a; no
  timeout / redirect flags; a form-data body is not reproduced). Outcome → the app-wide notice
  (`src/noticeStore.ts` / `AppNotice`).
- **Save response to file**: toolbar download icon (any view, once a response exists) → bound
  `SaveResponseToFile(tabID)`: native save dialog (`runtime.SaveFileDialog`, behind the
  `saveDialog` field so tests mock it), default name = request name (sanitized) + extension
  by Content-Type (json/html/xml/txt/bin), writes the full Go-side bytes; returns
  `{path, bytes_written, truncated_at_cap}`; cancel = no data, no error. The UI shows a toast
  (no layout shift), mentioning the 20 MB cap when it applied.
- **Controls never vanish or move on a mode/type switch**: what does not apply is disabled
  (muted, tooltip says why), not hidden — response toolbar, body content-type controls,
  Send/Cancel slot. New UI follows the same rule.
- **Any tab/modal content area that can grow unbounded must scroll within itself; headers and toolbars
  stay fixed; nothing may become unreachable at small window sizes.** `.group-content` clips
  (`overflow: hidden`), so a tab view fills it (`flex: 1; min-height: 0`) and gives its unbounded part
  its own `overflow-y: auto` box: env tab = fixed name/hint, the table in `.env-var-scroll` (sticky
  column heads, the append row last inside it); env list = the `<ul>` scrolls, "+ New environment"
  stays below; webhook tab = the open response section shrinks first (its body scrolls, ≥ 120 px),
  captures keep ≥ 200 px, the whole view scrolls only as a last resort. Modals scroll inside
  (`max-height`), their `h2` and last `.modal-actions` sticky. Layers: page content ≤ 21 (sticky
  heads, drop overlay, toasts) < `.modal-backdrop` 40 < dropdowns 50 < context menu 60. Checked at
  700 px with overflowing content (env, env list, proxy, webhook, history, examples, request
  Settings, folder Settings…, Settings).
- **Text size**: text is ≥ 12 px; bold tags, counters and glyphs ≥ 11 px (`TestMinimumFontSize` fails below 11). A CSS
  class name belongs to ONE kind of element: style.css is global, so grep a new name before using it.
- **Row drag and drop is the ONE reorder mechanism** for flat lists (no ↑ / ↓ buttons or Move up / down
  menu entries anywhere): `src/rowDrag.ts` (pointer wiring) + `src/rowOrder.ts` (order math, `saveOrder`,
  `reorderByIndex`; both unit tested) + `RowDragLayer.tsx` (ghost + insertion line, a portal). Same feel as
  the tree / tab drags: 5 px threshold (clicks and menus unaffected; the click after a drag is swallowed —
  `consumeClick`), insertion line (none for a no-op), Escape cancels, the scroll container auto-scrolls near
  its edges (below a sticky header: `stickyTop`; the pointer is clamped there, so a sticky head never
  swallows a target). Rows carry `data-drag-id`; rows with editable cells drag by their grip only
  (`handle`: env variables, Params / Headers / Form / Form-data rows — text selection in a cell never
  starts a drag), the rest by the row (minus buttons / inputs). Persistence = the surface's EXISTING order
  endpoint with the full new order, then the usual re-fetch; a failed save shows its message and the
  re-fetch restores the server's order (`saveOrder`): environments (`ReorderEnvironments`; the env switcher
  follows the same sort_order), variables (`ReorderVariables`), proxies (`ReorderProxies`), examples sub-tab
  (`ReorderExamples`), projects — switcher dropdown and Project settings — (`ReorderProjects`, only for the
  team owner / all-projects members: the endpoint needs every team project). Webhook endpoints have no
  server order: their sidebar order is LOCAL (`SetWebhookOrder`, settings `ui_webhook_order_<project>`;
  `ListWebhooks` applies it, unknown ids last). Key/value and form-data rows are draft rows: a drop is an
  ordinary edit (autosave). Tree example rows stay non-draggable.
- **Header editing helpers** (headers table — request editor and webhook response headers, one component;
  rules `src/headerComplete.ts`, CodeMirror sources `src/headerSources.ts` — no CM runtime imports, so the
  table doesn't load the editor bundle —, both tested): KEY cells complete header names outside an unclosed
  `{{` (that stays the `{{var}}` completion's: the sources use `completionSpot`), prefix then substring,
  case-insensitive, inserted in canonical casing; "Recently used" (local per project: `GetRecentHeaderKeys` /
  `AddRecentHeaderKey`, ≤ 30, newest first, recorded when a key cell is left with a key —
  `src/headerKeysStore.ts`) above "Common headers" (~40, each name once). VALUE cells: mime types only when the
  row's key is Content-Type. **"Use the Auth tab" hint** (`src/authHint.ts` rules + tests, `AuthHint.tsx`): a key
  icon on an ENABLED Authorization row while the request's own auth is inherit / none AND the auth it
  resolves to doesn't add that header itself (`managesAuthorization`: bearer / basic, or an API key / JWT
  sent as Authorization — the user-written header deliberately wins there); its menu: Convert to Bearer
  (value "Bearer <token>") / Convert to API key header / Dismiss for this request (local:
  `IsAuthHintDismissed` / `DismissAuthHint`). A conversion is ONE draft edit — auth set, the row DISABLED
  (not deleted: the undo) — so the autosave PATCHes both. Never automatic.
- **View-mode choices (sub-views, template/resolved, Pretty/Raw) are container state, not item state:
  changing the selected item never resets them; fall back only when the item can't support the mode,
  return when it can. Deliberate exceptions (response view auto-default on a new send) must be
  commented as such.** Rules in `src/viewChoice.ts` (tested): the choice lives in the tab's `TabState`
  (`historyView` History tab: section · Template | Resolved · Body | Headers · Pretty | Raw;
  `captureView` webhook tab; `exampleView` + `exampleMode` request tab), set through
  `controller.view` / `viewByKey`; details only COMPUTE what they show (`shownHistorySection`,
  `shownPart`, `shownTextView`, `effectiveView`, `shownResponseSection`) and never write a fallback
  back. The live pane keeps Body | Headers | Console across sends (Console without output shows Body).
- **Add missing variables** (env tab header button; `MissingVariablesModal`, rules `src/missingVars.ts`; Go
  `missing_variables.go` + `envs.MissingKeys` / `envs.CreateEmpty`, all tested): `MissingVariables(project, env)` =
  the server's `GET /projects/{id}/variable-keys` (every `{{key}}` the project's urls / rows / bodies / auth fields
  use + `gm.environment.get/set/unset` literals in scripts; `{{$…}}` excluded) minus the env's keys (a secret
  counts as present; case-insensitive, like the server's unique keys). Modal: checkbox list, all checked, Select
  all; "No missing variables — …" empty state. `CreateMissingVariables(env, keys)` creates each as a REGULAR
  variable with "" through `internal/envs` (the "$" rule applies), one failure doesn't stop the rest (listed by
  key, the dialog stays open); then the table + env context re-fetch. A general drift fixer, not an import step.
- **Env variables table rows** (`VariableRow`, `NewVariableRow`, rules `src/envRows.ts`, tested): rows
  are reconciled BY ID (`EnvVariablesView` store), so a re-fetch never remounts a row and focus
  survives a key commit. Tab order per row: key → type → value → next row's key (row actions are
  mouse-only, `tabIndex -1`; the secret reveal toggle too). The append row is COMPLETE from the start
  (key · type · value · disabled actions) and a draft until committed as a whole: Enter or Tab from
  its value → `CreateVariableWithValue` (one bound call: create + value through `internal/envs`, a
  secret's value stays local) and focus on the new empty row's key; focus leaving the row commits;
  Escape clears. Creates are queued in order (typing ahead is safe).
- **Icons**: inline SVGs on a 16 px grid in `components/Icon.tsx` (one component, `currentColor`,
  no icon font or package). Add shapes there; no text glyphs as icons.
- **Brand** (Ghostman): the MARK (a ghost, 64×64 filled path `GHOST_MARK_PATH` in `src/iconPaths.ts`, rendered by
  `components/BrandMark.tsx`, `currentColor`): top bar 20 px + the wordmark `ghostman` (lowercase as a logo,
  "Ghostman" in sentences), Login / Register / Unreachable 56 px above the title, empty states (empty pane,
  empty tree) muted at low emphasis (`.empty-mark`; `flex: none` — a bare svg in a flex column shrinks to 0).
  Type: Space Grotesk 600 (`@fontsource/space-grotesk`, latin-600 woff2 bundled by Vite — never loaded from the
  network; `--display`) for the wordmark and the auth titles only; body text stays the system font. Palette
  (tokens.css only): dark Ink #0f1117 bg · Night #171a23 panels · Ghost #f5f5f2 text · Mist #8a90a6 secondary ·
  Spectral #7b83ff accent (Ink text on it); light Ghost bg · white panels · Ink text · Mist darkened #565c70 ·
  Spectral Deep #4f56d9 accent (Spectral fails contrast on light). Accent = links, focus ring, primary
  button, active tab. Status / method / {{var}} / timing colors are NOT brand colors (status only). Every text
  pair in use is ≥ 4.5:1. App icon: `build/appicon.png` + `build/windows/icon.ico`.
- **`{{var}}` resolution** happens in Go at send time (`internal/engine/resolve.go` is the
  single source of truth, with its spec comment and table test): exact, case-sensitive
  keys; unknown keys and secrets without a local value stay literal and are reported
  (response banner); no recursion. **Generated variables** (`internal/engine/dynamic.go`, ONE implementation:
  `NowOffset` also backs the JWT `DynamicClaim`): a key starting with "$" is never read from the env map —
  `$uuid`, `$now` / `$now±N` (unix s), `$timestamp` (= $now), `$isoTimestamp` (RFC 3339 UTC), `$date` (local
  YYYY-MM-DD), `$randomInt` (0–999999), `$randomHex` (16 hex); exact keys; an unknown `$name` stays literal and is
  reported. One `Generator` per `ResolveSpec` call = per send: fresh per send, ONE value per distinct token
  text (deliberate deviation from Postman; `$now` and `$now+60` share one clock). Everywhere vars resolve (auth
  and JWT secret included); the JWT payload still leaves the `$now…` family to `SignJWT` (numbers, unchanged).
  `internal/envs.CheckKey` refuses variable keys starting with "$" (create + rename; scripts' new keys too).
  UI (display only, `src/dynamicVars.ts`, tested): own token style `.cm-var-dynamic` (`--var-dynamic*`; the JWT
  time claims use it too), hover = description + an example value + "generated at send time · one value per
  send", no edit actions; the `{{` popup's "Generated" group always last (`generatedOptions`, matched with or
  without "$"); the response banner names unknown generated vars and empty path vars apart (`unresolvedBanner`). Map = active env's regular values + local secret values.
  `src/vars.ts` mirrors only the token grammar for highlighting (keep both test tables in
  step). URL and raw body are CodeMirror editors with the shared highlight/hover extension
  (`src/codemirror.ts`); hover reads the Solid env store (`src/envStore.ts`), never the bridge.
  The params/headers/form tables use `VarCell`: a plain focusable div with `{{var}}` spans that
  mounts a single-line CodeMirror editor only while focused, hovered or editing in a tooltip
  (`src/cellMode.ts`), so a 30-row table has at most one or two live editors. The env
  variables table stays plain inputs.
- **`{{var}}` autocompletion** (rules: `src/varComplete.ts`, unit tested; glue: `varCompletion()` in
  `src/codemirror.ts`, added once in the shared factory, so the URL bar, raw body, table cells and
  auth fields all get it). The source answers ONLY inside an unclosed `{{partial` on the cursor's
  line ("{{" opens it at once; Ctrl+Space works there; anywhere else nothing pops); it re-runs on
  every keystroke (no `validFor`), so typing `}}` closes it; Escape closes, text stays. Options =
  every KEY of the project's environments, merged by key: **available** (in the active env:
  value preview ~30 chars, secrets a lock and no preview) always above **unavailable** (only in
  other envs, or no active env: dimmed `--var-unavailable`, env hint "in prod, staging +N",
  selectable); inside a group prefix before substring, then alphabetical (case-insensitive,
  inserted with its real case); `filter: false` keeps that order. A project without variables
  shows the disabled "No variables in this project" line. Accept inserts `KEY}}` (or only the
  key when `}}` already follows — the rest of an old key up to it is replaced) and puts the
  cursor past the braces. Data: `EnvContext.keys` (Go `envs.WithKeys`, bound context calls
  only: every env's keys + types + env names, values dropped in Go) in the env store snapshot —
  no bridge call per keystroke. **Keys**: in line editors Enter/Tab accept while a completion is
  active and are swallowed while it is pending (`enterAction`), so Enter never sends and Tab
  never leaves the field mid-completion; with no completion they Send / move focus.
- **Editing from the hover tooltip** (`tooltipActions` / `saveFromTooltip` in `src/vars.ts`,
  bridge calls in `src/varEdit.ts`): a resolved var shows Edit; a secret shows Reveal, then
  Edit (saved through `SetVariableValue`, so it stays local); an unresolved var with an active
  env offers "Create in <env>" (creates a regular variable). Edit pins the tooltip (stays open
  without the pointer); Enter or blur saves, Esc cancels; the env context is re-fetched after.
- **Theme** (palette: see Brand): System / Dark / Light in Settings, stored locally (settings key `theme`, bound
  `GetTheme`/`SetTheme`, works logged out); `<html data-theme>` selects a token set and
  "system" follows `prefers-color-scheme` live (`src/theme.ts`). **Every color is a design
  token in `src/tokens.css`** (CodeMirror theme and syntax colors included): no hex/rgb/hsl/
  white/black literals anywhere else in `frontend/src` — `ui_tokens_test.go` fails the build.
- **History** (local only, `history.go` + `internal/store/history.go`): Go writes one row at the
  end of every send (success or failure) from what it already has — template form (draft rows,
  body), resolved form (`engine.SentURL/SentHeaders/SentBody`), env id/name, response headers,
  body up to `history_max_response_bytes` (+ `resp_truncated`), size, error, hops. No extra
  bridge traffic. Settings keys `history_max_entries` (100/500/1000/5000/0, default 1000;
  pruned after every insert and when lowered — the UI asks "delete M oldest?" first) and
  `history_max_response_bytes` (1/10/50 MB or 0, default 10 MB); the engine's Go-side body cap
  is max(20 MB, setting), uncapped for 0. Deletes run `ReclaimSpace` (incremental_vacuum +
  TRUNCATE checkpoint; auto_vacuum INCREMENTAL since migration 00007) so the file shrinks.
  The History tab (typed tab `history`, profile menu → History; rules in `src/historyModel.ts`)
  lists SUMMARY columns only (`ListHistory`: filters in SQL, keyset pages of 100); the full
  entry (`GetHistoryEntry`, 256 KB body preview) is fetched on select. Detail: Template |
  Resolved, response (the shared viewer), timing; actions Restore to new request (project root,
  template form, `api.CreateRequestFrom`), Open original (disabled when gone from the tree),
  Copy resolved URL, Delete. `src/historyStore.ts` ticks after sends/clears so an open list
  re-fetches. The request editor's **History sub-tab** (`RequestHistoryPanel`) lists that
  request's sends (`ListHistory` with `request_id`, index from migration 00008); a row or
  "Open in History" opens the History tab filtered to the request (removable "Request: X"
  chip) with that entry selected, via `focusHistory` (consumed once).
  **Media responses** are stored like every body (bytes, any type). `engine.MediaKind`
  (Content-Type, else UTF-8 sniff) marks image / audio / video / pdf / binary; such a body is
  NEVER sent to the UI as text (Pretty/Raw/Wrap disabled with a reason). Images, audio and
  video load from the app-local route `/history-media/{id}` (`history_media.go`, an
  assetserver Middleware: dev and built apps; only those kinds, stored type, nosniff,
  no-store, sandbox CSP, Range via ServeContent), so `<img>/<audio>/<video>` stream from
  SQLite and nothing crosses the bridge; PDF / binary show a file card. Every entry with a
  response has **Save response…** (`SaveHistoryResponseToFile`: native dialog, name +
  extension by type incl. png/jpg/svg/mp3/mp4/pdf, the stored bytes).
- **Authorization** (a cascading setting WITHOUT a global level): requests and folders store
  `auth` = {type inherit | none | bearer | basic | api_key | jwt, bearer_token, basic_username,
  basic_password, api_key_name, api_key_value, api_key_in header|query, jwt_* (below)} **on the server**; values
  may hold `{{vars}}` (a secret var is the recommended way — literal text is synced to the team).
  Fields not matching the type are KEPT (server and UI; a mode switch changes only `type`).
  **Resolver** `resolveAuth` (`src/settingsResolver.ts`): bearer/basic/api_key/jwt at a level → that
  node's full config, stop; `none` → no auth, stop (source = that node); `inherit` → next folder;
  past the root → no auth (source "default", "nothing set in parents"). A request tab resolves
  its DRAFT's own config + its folders from the tree store (`effectiveAuthOf`), so labels follow
  edits, folder changes and moves live. UI: the **Auth sub-tab** and the folder **Settings…**
  modal share `AuthEditor` (mode select whose Inherit option names what it resolves to;
  fields are `VarField`s — standalone single-line CM editors from the shared factory; the
  basic password is masked (literal text as bullets, `{{vars}}` visible) with a reveal toggle;
  the mask is a CSS mark (`-webkit-text-security`), so it edits per character like a native
  password input — never a replace widget, which made the text one atomic block). The fields
  are wrapped in `<div>`s, NOT `<label>`s: a label cannot focus a CodeMirror field, so a click
  activated its first focusable control instead (the reveal button).
  Request auth rides the autosave (`api.BuildAuthPatch`: type + the changed fields); the folder
  modal saves auth + follow_redirects in ONE PATCH (`SaveFolderSettings`). Sub-tab dots: Auth
  when type ≠ inherit, Settings when follow ≠ inherit (`overridesSomething`). **Send**: TS passes
  the effective config (template form) + source in `SendOptions.auth`; Go resolves `{{vars}}`
  inside it (same env map, secret overlay, unresolved keys join the banner) and
  `engine.ApplyAuth` adds ONE derived row: `Authorization: Bearer …` / `Basic base64(u:p)` /
  the API key header, or `name=value` appended to the query. **User-written wins**: an enabled
  header with the same name (case-insensitive), or the same query param in the rows or the URL,
  means nothing is added. Being a plain header, a derived Authorization follows the cross-host
  redirect drop rule. History: the resolved copy has the derived header/param; `req_auth_json`
  (migration 00009) keeps the config as authored + its source; Restore sets that effective
  config explicitly on the new root request.
  **Auth-field memory** (Postman-style; rules `internal/authmemory`, glue `auth_memory.go`, local SQLite
  `auth_defaults` (project_id, auth_type, fields_json, updated_at), migration 00013): per project + type
  (bearer / basic / api_key / jwt — jwt remembers ALL its fields), the last values the user SAVED. Capture =
  after a successful `SaveRequest` / `SaveFolderSettings` whose patch changed at least one field of the saved
  type (`Captures`; a pure mode switch captures nothing, so switching onto another node's server-kept values
  never clobbers it) and whose type is not Empty; values verbatim ({{vars}}, {{$now…}}). Prefill = the mode
  select calls bound `SwitchAuthType(project, current, type)` (no server call): only the type changes, unless
  EVERY field of that type on the node is empty (`Empty`: text fields only — api_key `in`, jwt algorithm /
  add_to / base64 never count; jwt = secret AND payload empty) — then the memory is copied in; any value
  already there (typed, or kept by the server from an earlier switch) means nothing is touched. Prefilled
  values are ordinary edits (autosave / the modal's Save persist them); a note under the select says so until
  the next edit. Inherit / none: nothing either way. LOCAL ONLY by design: the values may be literal secrets
  (tokens, passwords, JWT secrets) — never synced, never logged (failures log the type only); same trust
  level as `secret_values` (README "History and secrets").
  **JWT** (Go: `internal/engine/jwt.go`, bound `PreviewJWT` in `jwt_preview.go`; UI: the jwt mode of
  `AuthEditor`, `JwtPreview`, `JwtHelp`, rules in `src/jwtAuth.ts`, all tested): a token TEMPLATE the
  client signs at send time — `jwt_algorithm` HS256 | HS384 | HS512 (golang-jwt), `jwt_secret` (a
  `{{secret}}` var recommended; hint under the field), `jwt_secret_base64` (bool), `jwt_payload` (JSON
  text), `jwt_add_to` header | query, `jwt_name` (default Authorization / token), `jwt_prefix` (header
  only, default "Bearer "; the field stays, disabled, for query). **Order per send**: ResolveSpec
  resolves `{{vars}}` in secret + payload (the `{{$now…}}` family is left alone and never reported)
  → `engine.SignJWT` ONCE after it (editor.go), so the token sent = the token in history: secret
  Base64-decoded when flagged (std / raw / url alphabets; invalid → abort), payload must be ONE JSON
  object ("" = {}; numbers kept exactly — UseNumber; else abort "not valid JSON (line L, col C: …)"),
  **dynamic claims** (`engine.DynamicClaim`): a string VALUE that is exactly `{{$now}}`, `{{$now+N}}`
  or `{{$now-N}}` becomes unix seconds (nested values too; anything else — "at {{$now}}", keys,
  `{{$now+1.5}}` — stays as written), then sign and `ApplyAuth` attaches `<name>: <prefix><token>` or
  `<name>=<token>` (user-written wins, the cross-host drop applies to Authorization, like every type).
  **Deliberate deviation from the banner rule**: an unresolved var in the SECRET aborts the send
  naming it ("JWT not signed: the secret uses {{JWT_SECRET}}, which has no value … on this machine")
  — never a token signed with a placeholder; unresolved payload vars stay literal + the usual
  banner. An abort is recorded in history (error, nothing sent). The resolved secret never leaves
  Go: not logged, not in history (template config + derived token only), not in `SendResult` or the
  preview (`jwt_preview_test.go` records the fake server, the log, every result and history).
  **Preview token** (popover under the fields, re-signed on every open, same env map as a send; no
  pre-scripts): decoded header + payload as signed NOW, the token's first / last 8 chars, the secret
  as WRITTEN with literal text masked (`maskedSecret`), notes for unresolved vars / no environment;
  errors are the send's own abort messages. The payload editor is the raw-body CodeEditor (JSON
  colors, `{{var}}` hover / completion, the Format button + Alt+Shift+F through `FormatJSONBody`);
  only there `{{$now…}}` highlight as resolved "time claim" pseudo-vars (`withTimeClaims` wraps the
  env display; `VarInfo.dynamic` = no edit actions). The ? popover documents the claims.
- **Import** (profile menu → Import…; Go: `internal/importer`, bound methods in `import_files.go`;
  UI: `ImportModal`, `ImportReport`, layout rules in `src/importReport.ts`). ONE file picker (.json / .yaml /
  .yml) for every kind; the sniffer routes by CONTENT: "openapi" 3.x → OpenAPI; "swagger" "2.0" → converted
  (kin-openapi `openapi2conv`) then the SAME OpenAPI mapper; "info"+"item" → Postman collection (v1 →
  "re-export as v2.1"); "values"+name/scope → Postman environment; anything else → one error naming all.
  YAML (yaml.v3) and JSON are read into an ORDER-PRESERVING tree (`tree.go`: spec order matters — tags,
  operations, body property order); Postman readers accept YAML through it too. Into the CURRENT project
  only, through EXISTING endpoints. `ChooseImportFile`: native open dialog (`openDialog` field, tests replace
  it) + `importer.Sniff`. `ImportPostmanCollection` / `ImportPostmanEnvironment` / `ImportOpenAPI` (one at a
  time, `importMu`) return the REPORT as their typed result. Pipeline: parse → **plan in memory** (pure, `PlanCollection` / `PlanEnvironment`) →
  execute in order (root folder + settings, then each folder top-down + its settings PATCH, requests:
  create + ONE contents PATCH; a rejected PATCH deletes the half-made request), progress events
  `import:progress` {done,total} after each item. A collection = ONE new root folder (name deduped
  "<name> (2)" against root folders), collection-level auth on it (the cascade reproduces Postman's);
  an environment = ONE new environment (deduped, never merged), variable writes through `internal/envs`.
  Mapping rules are the package doc + mapper.go: raw url verbatim ({{vars}} byte-for-byte) split into base
  + query rows (url.query wins, else parsed like the URL bar), `:key` path segments → `{{variables}}`
  (`pathVariables`: a url.variable value that is ONE `{{reference}}` → that reference, silently — the common
  case; a literal value → `{{key}}` + a warning naming the value; no value → `{{key}}`, ONE info note for all),
  methods outside the 7 → GET, raw content type from options.raw.language → Content-Type header →
  text/plain, urlencoded → form, formdata → form (text fields; file fields dropped; multipart noted),
  graphql → raw JSON {query, variables}, file / unknown / disabled bodies → none, auth bearer / basic /
  apikey (v2.0 object and v2.1 list forms) / noauth → ours, anything else → inherit, protocolProfileBehavior
  followRedirects → follow_redirects. Secret env values are NOT imported (key only); Postman-disabled
  vars import enabled. **Complete accounting by construction**: every mapping helper returns
  `(value, []Entry)`; every deviation has a code in `FallbackCodes`, and a test fails unless every code is
  produced by a fixture (`internal/postman/testdata`). Entries: severity imported | warning | dropped |
  failed, the FULL Postman path, plain-words message, action; original script text, dropped variables,
  keyless rows keep their text in `Detail`. No server limits are pre-checked: the server's own message
  lands in Failed. First server error → stop (no rollback; the banner says "delete that folder to undo"),
  plus "N more items were not imported". Report dialog: banner, then Imported (summary + created items
  with their new location, collapsed) / Imported with changes / Dropped / Failed, empty ones hidden;
  "Copy full report" copies Go's plain-text rendering (`Report.Text`, details included). After an
  import the tree and env context are re-fetched. Out of scope (backlog): curl paste, export, file bodies.
  **Scripts → gm** (`pmscript.go` `TranslateScript`, tested; `mapScripts`): "prerequest" → the node's
  pre_script, "test" → post_script (request, folder, collection = the root folder; several of a kind joined).
  Conservative, line-based: mechanical renames only where the meaning is the same (pm.environment /
  collectionVariables / globals / variables .get/.set/.unset → gm.environment.* — a header comment notes the
  one scope; pm.environment.name; pm.response.json() / text() / code → status / responseTime → durationMs /
  headers.get; pm.request.headers.get / remove / add({key, value}) / upsert({key, value}) → set; pm.request.method,
  url.toString(); CryptoJS.Hmac*/SHA256/MD5(…).toString() or .toString(CryptoJS.enc.Hex) → gm.crypto.* hex;
  console.* as is). Every other Postman line → `// [postman] <line>` (+ every line of a block it opens until
  its brackets close; a header comment explains the marker). Commenting part of an expression (a continuation
  line, a line closing brackets it did not open) or a result goja can't compile → the WHOLE script is kept
  commented. Report: fully translated → imported "… imported: N lines translated to gm.*"; with markers →
  warning "… imported: N translated, M as [postman] comments"; original text as the detail. Dropped with the
  text (old path): disabled in Postman, an unknown event, > 32768 chars after translation. Collection / folder
  variables stay DROPPED (values in the detail); the action points at Add missing variables.
  **OpenAPI** (`openapi.go`, `swagger.go`; same plan → execute → report): the spec → ONE root folder
  (info.title, deduped) with auth from the global security requirement; ONE level of tag folders by each
  operation's FIRST tag (declared order, then appearance; untagged → root); one request per path × method
  in spec order (name = summary → operationId → "METHOD /path", shortened past 100 chars + entry); URL =
  `{{BASE_URL}}` + path with `{p}` → `{{p}}` (ONE info note "N path parameters became {{variables}} — create
  them via Add missing variables …"); parameters path-level + operation-level
  (operation wins on name+in) → query / header rows, value = example / default / enum[0] / "", enabled =
  required (the rule is ONE report note); Accept / Content-Type / Authorization header params ignored (as
  the spec says); cookie params, TRACE, file fields dropped + entries. Bodies: JSON first (the media example,
  else GENERATED from the schema: example > default > enum[0] > const > type placeholder, readOnly left out;
  any local `#/...` JSON-pointer `$ref` resolved — specs point into `paths` too —, cycle guard → null + one
  entry per schema, nesting cap 8 → null + entry; one "N bodies generated — review" line), else urlencoded /
  multipart → form rows (required enabled), else raw with that type + entry; `*/*` with a schema → JSON +
  entry. Auth: http bearer → `{{TOKEN}}`, basic → empty, apiKey header/query → `{{API_KEY}}` (one "set your
  token" entry per scheme), apiKey cookie / oauth2 / openIdConnect / other → inherit + entry; an operation's
  own differing requirement → per-request auth when it maps, else an entry. Servers → ONE environment each
  (description, else host; deduped — names compare case-insensitively, like the server) with regular
  `BASE_URL` (variables' defaults substituted, else literal + entry; trailing "/" stripped; relative → entry);
  none → entry. Swagger: one environment per host (schemes merged, https preferred, entry); the converter
  loses map order, so path / method order is reapplied from the original file (property order inside bodies
  stays alphabetical). Report `notes` (info lines above the sections): "Converted from Swagger 2.0 before
  import.", the optional-parameters rule, "Created environments … — activate one to resolve {{BASE_URL}}".
  Environments are created after the folder tree; a failure there names them in the undo banner.
- **Scripts** (pre-request / post-response; Go: `internal/scripting` on goja, send wiring in `editor.go` +
  `scripts.go`; UI: `ScriptsPanel` / `ScriptEditor` / `ScriptHelp` / `ConsoleView`, rules in `src/scriptChain.ts`,
  `src/consoleView.ts`, `src/scriptDocs.ts`). Requests and folders store `pre_script` / `post_script` **on the
  server** (≤ 32768 chars; the request LIST omits them, GET/PATCH carry them; folders carry them in the list).
  Scripts ACCUMULATE — every folder's runs — they are NOT the inherit/override cascade. **Order per send**:
  folder pre-scripts OUTERMOST first → request pre-script → `{{var}}` resolution → send → folder post-scripts
  outermost first → request post-script. TS sends the folder chain (`SendOptions.folders`, `scriptChain` over
  the tree store, like settings resolution); the request's own scripts ride the draft. Pre-scripts run on a
  CLONE of the template BEFORE resolution: `gm.request` mutations reach THIS send only (the stored request is
  never modified), and `gm.environment.set` changes this send's resolution (token / signature use case).
  **Sandbox** (scripts are teammate code = untrusted): a FRESH VM per script (nothing leaks between scripts or
  sends), ECMAScript built-ins + the gm API only (no require / fetch / XMLHttpRequest / process / timers /
  files), 2 s budget via `vm.Interrupt` from a watchdog ("script timed out after 2s"), a heap-growth cap (256 MB
  while it runs — a doubling string OOMs Go, which is fatal), the send's cancel, a bounded call stack; empty
  scripts cost nothing (no VM). **gm API** (`api.go`; documented ONCE in `docs.go`, `TestDocsMatchTheAPI` keeps
  docs and VM in step; bound `GetScriptAPIDocs` feeds the ? popover): `gm.environment` get / set / unset (clears
  the value; the variable stays) / name — writes go to the ACTIVE env, queued in `EnvState.Pending` (the in-VM
  view updates at once) and applied after each script by `flushEnv` through `internal/envs`: a secret → local
  store only, a regular → server, a new key → a new regular variable; no active env → throws. `gm.request`
  method / url (template form) / headers + query get / set / add / remove / all / body get / set / bodyType —
  read-only in post-scripts. `gm.response` (post only) status / durationMs / headers / text() / json().
  `gm.crypto` hmacSHA256/1/512, sha256, md5, base64Encode/Decode, uuid, randomHex(n bytes), timestamp.
  `console.log/warn/error/info` (= `gm.console`), args formatted (objects as JSON), capped (500 entries, 10k
  chars each). **Failures**: a pre-script error (throw, timeout, syntax, API misuse, failed env write) ABORTS
  the send — `Problem` "pre-script of folder 'api v2' failed: Error: boom (line 3)" + the console; a
  post-script error goes to the console and the response shows normally; no response (send failed) → post
  scripts skipped with a console line. Script error messages are never logged (they may hold secrets).
  **UI**: request Scripts sub-tab (after Auth; dot when the request has a script; saves ride the autosave PATCH —
  `api.BuildRequestPatch` diffs them), folder Settings… → collapsible "Scripts" section (the modal scrolls; ONE
  PATCH with everything changed, `SaveFolderSettings(id, saved, next FolderSettingsInput)`). The editors are
  `createScriptEditor`: JS (@codemirror/lang-javascript), the shared theme + app shortcuts, NO `{{var}}`
  highlighting / completion; Ctrl+/ toggles JS comments there (code, unlike the raw body). They DO complete the
  sandbox globals from the ONE registry (Go `scripting.APIDocs`: group · name · usage · summary · example · where
  · returns — `TestDocsHaveReturnShapes`; the ? popover renders the same list): `gm.…` / `console.…` members
  (`src/scriptComplete.ts` + `src/scriptEditor.test.ts`; glue `scriptCompletion(phase, getEnv)` + JS
  `completionPath`, so strings and comments stay quiet), detail = signature → return shape; a function inserts
  `name()` with the cursor inside (`insertion`). **Phase rule** (each editor knows pre | post): out-of-phase members
  — `gm.response` (a namespace is pre / post when ALL its members are) in a pre-script, the `gm.request` mutators in
  a post-script — are OFFERED but marked "· post only" / "· pre only", dimmed and ranked last (CodeMirror can't
  disable an option; accepted anyway, the VM throws its own error). Inside the string literal of
  `gm.environment.get / set / unset("` (`envKeySpot`) the project's env keys, with the `{{var}}` popup's rules and
  grouping (`varOptions`: the active environment's first, others dimmed). **Hover** (`scriptHover`, `memberAt` /
  `hoverDoc`): a gm / console member shows its entry (call form → returns, summary, example, where — flagged when
  out of phase) in a `.cm-gm-hover` card. **Resizable** (`ScriptEditor` + `src/scriptResize.ts`): a handle under
  each editor drags its height between 80 px and 60 % of the pane it scrolls in (the sub-tab section / the folder
  modal — the pane still scrolls, nothing is trapped), live while dragging, saved on release per KIND (global:
  `ui_script_height_pre|post`, `SetScriptEditorHeight`, `GetUIPrefs`; 0 = default 150 px); double-click resets. Response pane
  **Console** tab (Body | Headers | Console): enabled whenever the send produced output (also after an abort),
  count badge, red with an error; per send, never persisted, cleared by every send. **History**: `console_json`
  (migration 00010) stores the output; the detail has a Console tab; the summary method / resolved copy are AS
  SENT (post-mutation), the template copy is the stored request.
- **Tunnels** (UI name everywhere — sidebar section, tab, menus; the API, Go and file names still say webhook) —
  live forwarding (Go: `internal/tunnel` — `forward.go` frame → local request → reply, `stats.go` ping stats +
  band, `manager.go` connections; glue `tunnels.go`; local SQLite `webhook_tunnel` (migration 00015); UI
  `TunnelLivePanel` / `TunnelPing` / `CaptureTiming` / `CaptureResponseView`, rules `src/tunnelModel.ts`, state
  `src/tunnelStore.ts`, all tested). **Mode** (synced, `SetWebhookMode` → PATCH `mode`): "Static response" |
  "Live tunnel" segmented control at the top of the tab; live relabels the response editor "Fallback response
  (used when the tunnel is offline)". **Local per machine** (`webhook_tunnel`: target_url, append_path (default
  on), fallback_on_local_failure, paused; `ListTunnelConfigs` / `SetTunnelTarget` (http(s) validated) /
  `SetTunnelPaused` / `SetProjectTunnelsPaused`): Live with no target → an inline prompt, nothing connects.
  **Runtime** (`syncTunnels`): ONE WebSocket per local row with a target, not paused, whose endpoint the server
  says is live — all at once, independent of tabs and of the current project; re-synced at startup / login,
  every minute, after every change here and after each tunnel-list fetch (`ResyncTunnels`); logout closes all.
  URL `ws(s)://<server>/api/v1/webhooks/{id}/tunnel` (https → wss), Bearer on the handshake, read limit 16 MiB.
  Per connection: backoff 1 s → 30 s (reset after a connection that came up), a wake (wall-clock jump = resume,
  interface addresses changed) retries at once; the server ending it on purpose stops it for good — 4000
  replaced (another app took it: "Reconnect" takes it back; never auto, they'd fight), 4001 / 409 static, 4003 /
  401 session, 4004 / 404 deleted (Ensure restarts all but "replaced" when desired again). **Frames**: a `req` is
  served in its own goroutine through the ENGINE (`engine.New(10 s)`, no redirects, no {{var}} / auth): method,
  target URL (append_path: target path + capture path, capture query added to the target's), headers verbatim
  minus Host / Content-Length / Connection / Accept-Encoding / hop-by-hop, Host from the target, + `X-Ghostman-Tunnel:
  <slug>` + `X-Forwarded-Host: <original>`; reply `resp` with the status, headers minus transport ones, body ≤ 1 MiB
  (+ `X-Ghostman-Truncated` when cut), timings {app_ms frame-in → frame-out, connect_ms (null = reused), wait_ms,
  download_ms, reused} from the engine's httptrace hop. Local failure (refused / timeout): 502 "ghostman tunnel:
  <reason>" — or, with fallback_on_local_failure, NO frame (the server falls back at its 15 s deadline).
  **Ping**: `{"type":"ping","t":seq}` every 5 s while connected, RTT on the app clock; no pong in 5 s = a missed
  (degraded) sample. Band from the 30 s average (missed counts as 5 s): good < 100 ms ≤ fair ≤ 300 ms < poor; 2+
  consecutive misses → poor + "unstable". 5-minute min / avg / max + sparkline, memory only. Events
  `tunnel:state` (one) / `tunnel:states` (after a sync) → `tunnelStore`. **Dots** (`tunnelDot`): gray off (static,
  no target, stopped) / gray "paused", amber pulse connecting / retrying, the band color while connected — the
  number (or word) always beside it. Sidebar row menu Pause / Resume tunnel; the section bar's ⋯ "Pause all
  tunnels" / "Resume all" (the project's tunnels with a local config). **Captures**: summary `responded_via` +
  `resp_status` + `total_ms` / `wait_ms` → chips (`captureChip`): ⇄ "201 · 62 ms · handler 41 ms", → 201 static,
  ⚠ 201 fallback, "… waiting" for a recent row not answered yet (the server stores before answering; polling
  re-reads from before the oldest pending row for ≤ 30 s — `pollCursor`, rows replaced in place by id). Detail:
  Request | Response sent | Timing (`TabState.captureView.captureSection`): the snapshot (status, headers, body
  via the viewer, truncated badge; "not recorded (older capture)") and the timing table — one bar per measured
  metric, server rows (Total, Body read, Tunnel leg, Respond) and, tunneled only, app rows (App, Connect —
  "reused" —, Handler (wait), Download), each clock scaled to its own max (never one stacked bar); absent → "—".
- **Tunnels: capture side** (capture endpoints; Go: `api` webhooks client + `CaptureDraft` in `internal/api/webhooks.go`,
  bound methods in `webhooks.go`; UI: `WebhooksPanel`, `WebhookView`, `CaptureDetailView`, `PlainEditor`;
  rules in `src/webhookModel.ts` + `src/webhookPoll.ts`, both unit tested; shared state `src/webhookStore.ts`).
  The server owns endpoints (slug, preferred domain, configured static response) and captures; `GET
  /api/v1/meta` lists the capture domains (first = default; empty = feature off). **Section**
  (`WebhooksSection`, the first section of the sidebar's bottom area): bar chevron · "Webhooks" · count · "+",
  collapsed by default — the sidebar is a column (`.sidebar-stack`): the tree (`nav.tree-sidebar`, its own
  scroll — the tree DnD scroller, so auto-scroll follows the reduced height; a tree drag released over the
  bottom area drops nothing) above the area (height, divider and expanded state: `SidebarPanels`). "+" → inline name form; the server's errors are shown verbatim
  (quota 409, invalid-domain 400), except the not-configured 409, which Go marks `code
  hooks_not_configured` and the UI explains ("not set up on this server … HOOKS_DOMAINS"; also when meta
  is empty: "+" disabled with that reason). Rows: icon · name · unseen badge · listening dot (green =
  polled, amber = last poll failed, muted = paused / no tab) · ⋯ (Open, Rename inline, Copy URL = path form,
  Delete with confirm "captured requests are deleted too"). Click opens / focuses the tab. **Tab**
  (`webhook`, persisted like env tabs, synced with `ListWebhooks`: renames relabel, deletes close): name +
  pulsing listening dot; domain `<select>` (meta order, default marked; a change PATCHes and re-fetches; a
  stored domain the server no longer offers shows the default + a muted hint); URLs, always https:
  PRIMARY `https://{domain}/h/{slug}`, secondary `https://{slug}.{domain}/` ("requires wildcard DNS"), each
  with Copy. "Response to senders" (collapsible, state kept per tab in memory): status (100–599, validated
  in TS and Go; an invalid one is left out of the save), headers = the shared `KeyValueEditor` (kind
  headers: toggles + bulk), body = `PlainEditor` (`createPlainEditor`: no `{{var}}` machinery; JSON colors
  when the configured Content-Type is JSON). Autosave like requests (600 ms, `createAutosaver`, changed
  fields only, SaveIndicator; flushed on unmount and on quit via `flushWebhookEdits`). **Captures**:
  newest first (method · path+query · content type · size + scissors when the server kept less · source IP
  · relative time); empty → "Waiting for requests…". The detail (history-like) shows headers and the body
  through the shared viewer (`GetCaptureDetail`: Go-side 256 KB preview, pretty JSON, media kind; the full
  capture is cached Go-side for jq / copy / save — `EvalCaptureFilter`, `CopyCaptureBody`,
  `SaveCaptureBodyToFile`, …); a media / binary body is never text: `MediaPreview` file card with Save.
  Clear all (inline confirm) empties the list; the cursor stays. **Copy as request** = ONE bound call
  (`CopyCaptureAsRequest` → `api.CopyCaptureAsRequest`: GET webhook + capture → `CreateRequestFrom` at
  the project root, "<endpoint> capture"; URL = the captured path, query → enabled param rows, method (non-
  editor methods → GET), headers minus Host / Content-Length / Connection / Accept-Encoding, body raw with
  the captured Content-Type; auth inherit), then tree re-fetch + open. `GetCapture` reads up to 4 MB (the
  server keeps ≤ 1 MB of body = ~1.37 MB base64; the client's default cap is 1 MB). **Polling**
  (`createPoller`): every 2 s per OPEN webhook tab, also in a background group or behind another tab (feeds
  live in `webhookStore`, not the component — groups mount only their active tab); `PollCaptures(id,
  after)` pages ascending (≤ 10 pages per poll); one in flight per endpoint; paused on window blur
  (minimize included), an immediate catch-up poll on focus; errors → amber dot + tooltip, silent retry; a
  404 closes the tab with a one-line notice and re-fetches the panel. The first answer is the backlog (not
  "new"); later rows prepend (≤ 500 kept): at the list's top they just appear, scrolled away the reader's
  row stays put (`overflow-anchor`) and an "N new ↑" chip scrolls to the top; while the tab is not its
  group's active tab the count is "unseen" (tab badge + panel row badge), cleared when it is shown.
- **Request timeouts** (a cascading setting WITH a global level; Go: `internal/api/timeout.go`, bound `timeouts.go`,
  engine `SendOptions.Timeout` / `TimeoutSource`; UI: `TimeoutSettingRow`, rules `src/timeoutSettings.ts` +
  `resolveTimeout` in `src/settingsResolver.ts` (both tested), global store `src/timeoutDefault.ts`). Requests and
  folders store `timeout` = {mode inherit | global | custom, timeout_ms (custom only, 1000–600000)} **on the
  server** (lists + GET). Global default local: settings `request_timeout_seconds` (1–600, default 30;
  `GetRequestTimeoutDefault` / `SetRequestTimeoutDefault`, Settings modal "Default request timeout (seconds)").
  **Resolver**: custom (valid ms) → that value from that node, stop; global → the global value, stop; inherit (and
  custom without a value, unknown modes) → next folder; past the root → global. UI row (request Settings tab —
  saved at once via `SetRequestTimeout`, then the tree re-fetch — and the folder Settings… modal — in its ONE PATCH,
  `FolderSettingsInput.timeout`): Inherit "— currently: 5s (from folder ‘slow-reports’)" / "30s (global)" · Use
  global "— currently: 30s" · Custom + whole seconds (1–600, committed on Enter / blur; invalid → not saved + why);
  the Settings sub-tab dot includes it (`timeoutOverrides`). **Send**: TS passes `SendOptions.timeout_ms` + its
  source in Go's words (`errorSource`: "set on this request" / "set on folder 'X'" / "global default"); the
  engine's ONE `context.WithTimeout` per send is the OVERALL deadline (the whole redirect chain; no per-hop
  transport timeout), fixed when the send starts (later setting changes don't touch sends in flight); the error
  "request timed out after 5s (set on folder 'slow-reports')"; the failed hop keeps its phase in the timing panel.
  Separate on purpose: scripts' 2 s budgets, tunnel replays' 10 s. Code generation uses the resolved value.
- **Proxies** (Go: `internal/api/proxies.go`, bound `proxies.go`, engine `internal/engine/proxy.go`, fixture
  `internal/testproxy` + `tools/testproxy`; UI: `ProxiesSection` / `ProxyView` / `ProxySettingRow`,
  rules in `src/proxySettings.ts` + `resolveProxy` in `src/settingsResolver.ts`, both unit tested; state
  `src/proxyStore.ts`). Per-project objects on the server like environments: name, type http | https | socks5,
  host, port, username, bypass (comma-separated). **Sidebar section** (`ProxiesSection`, the second section of
  the bottom area): rows type chip · name · host:port (muted) · a dot on the project's global default
  (`isGlobalDefault`); "+" in the bar creates one (http localhost:3128) and opens its tab; click opens the
  proxy's tab; row menu Open · Rename (inline) · Set as global default (`setDefaultEntry`: disabled on the
  current default; writes the local `proxy_global_<project_id>`) · Delete (confirm "requests using it will fall
  back to inherit"). Tab `proxy`
  (the form; autosaved like a request — 600 ms, `UpdateProxy(id, saved, next)` PATCHes the changed fields — plus
  the PASSWORD: password input with reveal, "stored only on this machine", saved locally as you type
  (`SetProxyPassword`, 400 ms; "" removes), status line `passwordStatus`). Tabs follow the list (renames
  relabel, deletes close); `DeleteProxy` also deletes the local password. **Cascade** (auth-shaped, WITH a
  global level): requests and folders store `proxy` = {mode inherit | global | none | proxy, proxy_id} on the
  server (lists carry it; tree nodes keep it); `resolveProxy`: proxy + a known id → that proxy, stop; proxy with
  a deleted / null id → treated as inherit; none → direct, stop; global → the global default, stop; inherit →
  next folder; past the root → the global default. Global default per project, local: settings
  `proxy_global_<project_id>` = none | <proxy_id> (`GetProxyGlobal` / `SetProxyGlobal`; Settings modal →
  Proxy dropdown; an id no longer in the list reads as none). UI row (`ProxySettingRow`, request Settings tab —
  saved at once via `SetRequestProxy`, then the tree re-fetch — and the folder Settings… modal — in its ONE
  PATCH via `SaveFolderSettings`, `FolderSettingsInput.proxy`): Inherit "— currently: Local squid (from folder
  ‘api’)" / "direct (global default)" · Use global "— currently: …" · No proxy · Use proxy… + dropdown; a
  setting pointing at a deleted proxy shows as Inherit with a note; the Settings sub-tab dot includes it
  (`proxyOverrides`). Labels re-resolve live from the tree store + proxy store. **Send**: TS passes the resolved
  id (`SendOptions.proxy_id`, "" = direct); Go loads the proxy fresh (404 → "the proxy … no longer exists"),
  adds the local password and hands `engine.Proxy` over. Credentials only with a username AND a local password;
  a username without one → sent WITHOUT credentials + `SendResult.proxy_warning` ("proxy password not set on
  this machine (X) — sent without credentials"), shown as a banner like unresolved vars. Engine: one cached
  client per proxy config; http/https → `Transport.Proxy` (Basic Proxy-Authorization, also on CONNECT);
  socks5 → `golang.org/x/net/proxy` dialer (user/pass auth). **Bypass** (`engine.Bypassed`, table-tested):
  entries trimmed, case-insensitive; `*.suffix` = any subdomain, NOT the bare domain; anything else exact
  (hosts, `localhost`, IPs); matched per HOP against its URL host (after {{var}} resolution) → that hop goes
  direct, redirect hops otherwise keep the proxy. Hops through a proxy carry `proxy` (its label) and
  `remote_addr` = the PROXY's address; a failure reaching / tunnelling through it is failed phase `proxy` (the
  transport's "proxyconnect" OpError or the SOCKS dial) — timing panel "failed during proxy connect — …", the
  request error "could not connect through the proxy X (addr): …". History: `proxy_label` (migration 00012)
  names the proxy of the first hop ("" = direct), shown in the detail's Resolved form; never the password. With
  no proxy resolved the engine's default transport still honours HTTP(S)_PROXY from the environment, as before.
- **Versioning, releases and in-app updates** (Go: `internal/updater` — semver, client, download / verify /
  apply —, glue `updates.go`; release tooling `cmd/release` + `cmd/release-keygen`; UI `UpdatePopup` /
  `AboutSection` / `ReleaseNotesView`, rules `src/updateModel.ts` (tested), state `src/updateStore.ts`; README
  "Releasing"). Build-time ldflags: `main.appVersion` (strict semver; default `dev` = never updates; `--version`
  prints it), `main.updateURL` (default `https://api.ghostman.uz`; updates ALWAYS come from it, never from the
  Settings server URL), `main.releaseKeyOverride` (test builds only). The ed25519 public key is the constant
  `updater.ReleasePublicKey` (empty → no updates offered); the private key lives OUTSIDE the repo (keygen refuses a
  path in a git repo; `.gitignore` guards `*.key` & co.) — never commit one. **Check**: at startup (non-blocking)
  and every 6 h when `update_auto_check` ≠ "0"; `GET /releases/latest?os=&arch=`; newer semver, not in
  `update_skipped` (JSON), with an asset for this OS/arch → `update:available` event; anything else (network
  error, no asset, 404) is logged only, never a popup. Manual `CheckForUpdates` also reports skipped ones.
  **Apply** (`ApplyUpdate`): exe folder not writable → status `manual` + download URL ("can't update itself
  here"); download to a temp file with `update:progress` (throttled) + cancel; verify SHA-256 AND the ed25519
  signature (failure → nothing installed, message says so); `selfupdate.Apply` keeping `<exe>.old`; never a
  downgrade. **Restart now** = `RestartToUpdate`: flag + `runtime.Quit`, i.e. the normal save-on-quit handshake;
  `main` relaunches after `wails.Run` returns. **UI**: popup = bottom-right card, NOT modal (z 30, under modals):
  notes (Go-rendered goldmark, raw HTML off → sanitized; links open in the system browser, http(s) only) ·
  Skip this version / Later / Update now → progress + Cancel → Restart now / On next launch; reopening after an
  error / cancel shows the offer again. Profile menu: dot on the badge + "Update available". Settings → About:
  version, Check for updates (inline result), auto-check toggle, Release notes. Tab kind `changelog` (persisted
  like env tabs; `ListReleases`: every release, installed / yanked marked). **Publishing**: `CHANGELOG.md`
  sections `## X.Y.Z — YYYY-MM-DD` are the notes; `task new_release VERSION=x.y.z` (refusal matrix: clean, on main,
  not behind origin, semver, > latest published, changelog section — none for VERSION but entries under
  `## Unreleased` → that heading becomes `## <VERSION> — <today>` under a fresh empty `## Unreleased`, committed
  "release <VERSION>" and main pushed BEFORE the tag; `DRY_RUN=1` prints that rename; then tag `v<VERSION>` + push → CI
  `.github/workflows/release.yml`; `LOCAL=1` builds + publishes this OS here; `DRY_RUN=1` checks only);
  `cmd/release --ci` signs `ghostman-<os>-<arch>[.exe]` with `GHOSTMAN_SIGNING_KEY` and uploads them in ONE
  multipart call with `GHOSTMAN_RELEASE_TOKEN`, add-only (existing assets skipped). **CI**: jobs version → build
  (matrix windows-latest + ubuntu-22.04 with WebKitGTK 4.1 — 4.0 is gone from Ubuntu 24.04+; continue-on-error per
  OS; `--version` smoke check; artifact `ghostman-<os>-<arch>`) → ONE publish job when ≥ 1 build succeeded
  (`--expect` the matrix's platforms, `--summary $GITHUB_STEP_SUMMARY`: published / already published / not built /
  Failed + "Nothing was published"); workflow_dispatch `version` re-builds an existing tag to add a missing OS;
  concurrency per version; `contents: read` (publish job: `write`, for the GitHub Release only); actions/* only,
  major-pinned; repo variable `UPDATE_URL`. The publish job runs the TOOL from the workflow's commit and reads only
  the tag's CHANGELOG.md. **GitHub Release** = a mirror of the server's release (`cmd/release mirror`: the server's
  bytes verified with the shipped key + SHA256SUMS + the server's notes; add-only; `--latest` only for the newest
  non-yanked version) — the update server stays the source of truth. macOS is deferred, never
  excluded: OS / arch are data everywhere (`darwin`, `universal` accepted by discovery).
- **Windows installer** (NSIS via `wails build -nsis`: `build/windows/installer/project.nsi` — OURS; Wails re-renders
  `wails_tools.nsh` from its own template on every `-nsis` build and writes `tmp/` (the WebView2 bootstrapper): both
  generated, gitignored, never edited. Every Ghostman value is a `!define` in project.nsi BEFORE the include, which
  wails_tools only fills when undefined; Wails' macros are used as they are). `Ghostman-Setup-<version>.exe`:
  **per user, never elevated** (`RequestExecutionLevel user`, `%LOCALAPPDATA%\Programs\Ghostman`, every registry
  write under HKCU) because the in-app updater replaces `Ghostman.exe` in place and must not need UAC; an admin scope
  is a compile error. The version is read from the packaged exe (`--version`, `!system` at compile time — ONE source;
  `dev` → no installer). Pages welcome · folder · progress · finish ("Launch Ghostman" + "Create a desktop shortcut",
  both ticked; /S creates the desktop shortcut too); no licence / component page. HKCU `…\Uninstall\Ghostman`:
  name, publisher "Ghostman", version, icon, size, (quiet) uninstall string, `InstallLocation` (re-installs go there:
  in-place upgrade, one entry, shortcuts kept; /D wins). WebView2: Wails' check (HKLM or HKCU key) + its bootstrapper
  when missing, run non-elevated (installs per user). **Running app**: `$INSTDIR\Ghostman.exe` or `.old` (the
  updater's previous exe = the running file until restart) that can't be opened for writing = running → Retry /
  Cancel (on leaving the folder page, in the install section, in the uninstaller's init); never killed, never by
  process name (a portable copy elsewhere is irrelevant). **Uninstaller** removes OUR files only (exe, `.old`,
  selfupdate's `.Ghostman.exe.new`, the write probe, uninstall.exe — never `RMDir /r $INSTDIR`), both shortcuts,
  the WebView2 cache `%APPDATA%\Ghostman.exe`, the HKCU entry, then the folder if empty; then asks "Also delete local
  data (history, secret values, session)?" — default No; Yes removes `%APPDATA%\Ghostman` (app.go `databasePath`;
  never moved: portable and installed copies share it). /S keeps it unless `/DELETEDATA`. **App side**
  (`install.go` rules + fake-entry tests, `install_windows.go` registry, `install_other.go` none): installed = the
  HKCU entry exists and its `InstallLocation` (else the uninstall string's folder) is this exe's folder
  (case-insensitive); then at startup and right after a successful in-app update `DisplayVersion` is set to the
  running / new version (only when it differs; never for `dev`); a portable exe never writes the registry. Settings →
  About shows "Installed" / "Portable" next to the version (`UpdateInfo.install_kind`; nothing off Windows).
  **Release**: the Windows job runs `wails build -nsis` (NSIS from the image or choco) — ONE build, the installer
  wraps the very exe that is smoke-checked and published; an installer failure only warns. The publish job's
  `cmd/release installer` (installer.go, tested) attaches it to the GitHub Release ONLY when this run's exe is
  byte-identical to the update server's (a re-run's rebuild is not), with an ed25519 `.sig` (same key, verified
  against the shipped public key first) and a SHA256SUMS line; the summary lists name, size, SHA-256 or why not. It
  is never an update-server asset (DiscoverAssets ignores the name) nor part of the updater. No Authenticode yet: the
  marked places are release.yml (after Build) and project.nsi (`!finalize`). Smoke test: `.github/workflows/
  installer.yml` (silent install / over it / running blocks / keep + delete data / startup DisplayVersion).
- **Agent access (MCP)** (Go: `internal/mcp` — server runtime, guard, `Add` / `Fail` —, `agent_access.go` settings +
  lifecycle, tools `agent_tools.go` / `agent_tools_env.go` / `agent_tools_run.go`, cascade mirror `internal/cascade`; UI
  `AgentAccessSection` in Settings, the top-bar `.agent-indicator`, rules `src/agentAccess.ts` + `src/agentChanges.ts`
  (tested), state `src/agentStore.ts`). A local MCP server inside the app (official Go SDK
  `github.com/modelcontextprotocol/go-sdk`, Streamable HTTP, `http://127.0.0.1:<port>/mcp`). **Binds 127.0.0.1 ONLY**
  (never configurable); Host must be `127.0.0.1:<port>` / `localhost:<port>` and an Origin, if any, a localhost one
  (DNS-rebinding guard, 403); `Authorization: Bearer <token>`, constant-time compare, else 401. Local settings only:
  `mcp_enabled` (off by default), `mcp_port` (7411; 1024–65535), `mcp_token` (32 random bytes hex, made on the first
  enable; Regenerate restarts the server so the old one dies at once) — never sent to the Ghostman server, never
  logged. Starts at app start when enabled, applies toggles / port changes at once, a port in use = not running +
  the reason in Settings (no fallback port), stopped first on shutdown. **Scope** = the project open in the app
  (`current_project_id`); `open_project` switches it through SelectTeam / SelectProject (the UI follows); not signed
  in / no project → a tool error, the server keeps running. **Tools** (`wantAgentTools` in `agent_tools_test.go` is
  the exact list) call the SAME Go functions as the bound methods (validation, errors, secrets routing through
  `internal/envs`, auth memory); every input struct's `jsonschema` tags are its agent-facing docs. A tool error is
  ONE sentence (`mcp.Fail`, isError result); a server 404/403 → "Not found (or no access)."; delete tools say
  "Immediate". `send_request` = `editor.go`'s ONE send path with `sendControl{source: agent, envID}` (own inflight
  slot, no tab state, history `source = 'agent'`, migration 00016) and the cascade resolved in Go (`internal/cascade`,
  the TS resolver's mirror, table-tested); it returns the body AS RECEIVED (no masking), text ≤ 256 KB
  (`truncated` + size), binary → type + size, per-hop timing, console, script errors; a failed send is `ok: false`,
  not isError. NEVER exposed: projects / teams / members / invitations / account, clearing history, app settings,
  updates, tunnel control, secret values (list_environments: key + `secret` + `has_value`), proxy passwords
  (`has_password`), flipping a variable's type; `generate_code` keeps `{{vars}}`, `get_history_entry` masks the
  entry env's secrets in the resolved form. **UI follow-up**: every mutation emits `agent:changed`
  {kinds, request_ids, deleted_ids}; MainScreen runs the usual refresh, reloads clean open request tabs, keeps a draft
  with unsaved edits behind the "changed on server" notice (Reload / dismiss; `TabState.serverChanged`), and tabs
  of deleted items close with a one-line notice. History rows of agent sends carry the `agent` tag. The indicator
  (running only; tooltip = the port) opens Settings scrolled to the section.
- **Current team/project** live in Go (`internal/workspace`), persisted in settings
  (`current_team_id`, `current_project_id`) and validated against fresh server lists on every
  load: a vanished team falls back to the first team with no project, a vanished project to no
  project; switching team selects its first project. Views tied to a team/project close when
  the selection changes. The UI refreshes on window focus, when a switcher opens, and via ↻.
- Dropdowns close on outside click and Escape. Destructive actions confirm inline.

## Code layout

```
main.go, app.go          Wails bootstrap + the bound App struct (thin: delegates to internal/)
teams.go                 bound team/invitation methods: thin {data, error} wrappers over api
projects.go              bound project/access methods (same pattern)
workspace.go             bound current-team/project selection (LoadWorkspace, SelectTeam, SelectProject)
tree.go                  bound folder/request methods + local tree state (GetTreeState/SetTreeState)
editor.go                bound editor methods: SaveRequest (autosave patch), SendRequest/CancelRequest,
                         GetTabs/SetTabs (legacy tab list), quit handshake
layout.go                bound editor-group layout per user + project (GetLayout/SetLayout, migration)
history.go               history write path (recordHistory) + bound history methods (list, entry,
                         delete, clear, storage info, retention settings, restore)
history_media.go         /history-media/{id} + /response-media/{tab} media routes; SaveHistoryResponseToFile
response_filter.go       jq filter bar: Eval/Copy/Save(Response|History)Filter…, parsed-body caches, warm-up
environments.go          bound environment/variable methods + local secret access
theme.go                 bound theme preference (GetTheme/SetTheme, local settings)
uiprefs.go               bound layout prefs (GetUIPrefs, SetSidebarWidth, SetResponseWrap)
responses.go             full response bodies per tab (Go-side), SaveResponseToFile, ReleaseResponse
sidebar_panels.go        bound sidebar bottom-area state per project (GetSidebarPanels/SetSidebarPanels)
proxies.go               bound proxies: CRUD, local passwords, per-project global default,
                         SetRequestProxy, sendProxy (load + local password at send time)
request_files.go         multipart file fields: local paths (Choose/Clear/Rename/ListRequestFiles), attachFiles at send
dialog_dev.go            devdialog build tag only: scripted open dialog for UI verification
tunnels.go               bound tunnels: modes, local configs (target / pause), sync of the running set, states
webhooks.go              bound webhook capture: endpoints, PollCaptures, capture detail / jq / save / copy,
                         CopyCaptureAsRequest
path_sweep.go            one-time sweep of retired ":id" path variables into {{vars}} (internal/pathsweep)
missing_variables.go     bound Add missing variables: MissingVariables / CreateMissingVariables
import_files.go          bound import: ChooseImportFile, ImportPostmanCollection/Environment, ImportOpenAPI (internal/importer)
scripts.go               send scripts: gatherScripts (run order), cloneSpec, flushEnv (env writes via envs), GetScriptAPIDocs
examples.go              bound saved response examples: list/detail/edit (Go-side cache, diffed PATCH), save from
                         a tab's held response or a history entry (1 MB cap refusal), reorder, body to file
body_format.go           bound FormatJSONBody (raw body Format; rules in internal/jsonfmt)
auth_memory.go           auth-field memory: capture after auth saves, bound SwitchAuthType (rules in internal/authmemory)
jwt_preview.go           bound PreviewJWT (Auth tab "Preview token"; signing rules in internal/engine/jwt.go)
codegen.go               bound code generation: GenerateCode / GenerateCodeForRequest / HistoryCurl, prefs, targets
redirects.go             follow-redirects: local global value, node setters (server), SaveFolderSettings
                         (folder auth + follow in one PATCH), legacy local→server push
agent_access.go          Agent access (MCP): local settings, server lifecycle, bound Get/Set/Regenerate, agent:changed
agent_tools*.go          the MCP tools (one per user action in the open project; exact list in agent_tools_test.go)
updates.go               in-app updates: periodic check, ApplyUpdate (download/verify/swap), skip, restart, ListReleases
install*.go              installed vs portable (Windows installer's HKCU entry), DisplayVersion sync; _windows / _other
build/windows/installer/ project.nsi (ours; the Windows setup wizard) — wails_tools.nsh + tmp/ are generated
ui_tokens_test.go        fails on color literals outside frontend/src/tokens.css
cmd/release/             release tool: changelog section, asset discovery, signing, add-only upload, `tag` checks,
                         `installer` (the Windows installer for the GitHub Release: same-exe check, .sig, summary)
cmd/release-keygen/      generates the ed25519 release keypair (private key outside the repo)
internal/updater/        semver, releases client, download, sha256 + ed25519 verify, selfupdate apply, notes HTML
internal/engine/         HTTP request engine (the product core)
internal/mcp/            local MCP server: loopback listener, Host/Origin guard, bearer auth, tool helpers, client
internal/cascade/        Go mirror of the cascading-settings resolver + script chain (UI-less sends: agent tools)
internal/api/            typed client for the Ghostman server API (/api/v1)
internal/session/        server URL resolution, auth state machine, login/logout/settings
internal/workspace/      current team/project selection: persist, validate, fall back
internal/envs/           environments: active env, variables with local-only secrets, var map
internal/pathsweep/      rules of the path-variable sweep (":key" → cached value or {{key}})
internal/tunnel/         tunnel client: frames → local requests via the engine, connections (backoff, wake), ping stats
internal/importer/       import: sniff, ordered tree, pure planners (Postman mapper/env, OpenAPI + Swagger conversion),
                         executor, report (+ testdata fixtures)
internal/testproxy/      HTTP (forward + CONNECT) + SOCKS5 test proxy with auth and a request log
                         (tests; `go run ./tools/testproxy -addr 127.0.0.1:3128 [-user u -pass p]`)
internal/scripting/      pre/post scripts: sandboxed goja VM per script, watchdog budgets, gm API, console, API docs
internal/authmemory/     auth-field memory rules: which fields a type has, Empty, Captures, Switch (prefill)
internal/jsonfmt/        Format JSON for template bodies: mask {{vars}} outside strings, indent, restore
internal/codegen/        code snippets: one template per language over engine.Prepared; quoting; golden + round-trip tests
internal/filter/         jq (gojq) evaluation for the response filter bar: parse once, cap, note
internal/store/          SQLite open/migrate, sqlc output (*.sql.go, db.go, models.go)
  migrations/            goose SQL migrations (embedded, also the sqlc schema)
  queries/               sqlc query files
frontend/                Vite + Solid + TS
  src/components/        one component per file
  wailsjs/               generated by Wails (bindings + models) — do not edit by hand
```

## Workflow

- `task dev` / `task build` / `task test` / `task lint` / `task frontend:check`
- CI: `.github/workflows/test.yml` runs the same (Linux, `-tags webkit2_41`, frontend built first for the embed) on
  every push / PR to main; README badges: latest release, release date, release workflow, tests.
- Release: CHANGELOG.md section (or entries under "## Unreleased", promoted by the release), then
  `task new_release VERSION=x.y.z` (README "Releasing"); `task build VERSION=x.y.z` versions a local build
  (unversioned = `dev`).
- Every session that changes what users see or do adds a line under '## Unreleased' in CHANGELOG.md, in user-facing words. Internal refactors, tests and docs need no entry.
- Windows installer: `task build-installer VERSION=x.y.z` (NSIS `makensis` on PATH) → `build/bin/Ghostman-Setup-x.y.z.exe`.
- Linux binary: `task build:linux` (Docker, any host — Wails v2 cannot cross-compile to Linux;
  `build/linux/Dockerfile`, WebKitGTK 4.1 via `-tags webkit2_41`) or `task build:linux:native`.
- After changing SQL in `migrations/` or `queries/`: `task sqlc` (never edit generated `*.sql.go`).
- New migration: `task migrate:create -- <name>`.
- Frontend unit tests (vitest, pure logic only, node environment): `task frontend:test`;
  `task test` runs Go + frontend tests.
- After changing bound Go method signatures or their structs, `wails dev`/`wails build`
  regenerate `frontend/wailsjs/` (or run `wails generate module`).

## Backlog (deliberately deferred)

- Tunnels: an explicit "fallback" reply frame (server) so "fallback on local failure" answers at once instead of
  at the 15 s deadline; TLS options for https targets (self-signed local servers).
- Webhooks: media preview of capture bodies (placeholder + Save for now); websocket push (polling by
  design); webhooks outside the current project; custom slugs; capture counts on panel rows without an
  open tab.
- Variable usage search; env duplication;
  dynamic/generated variables.
- Proxies: PAC files, per-proxy TLS options, a "test connection" button, proxy for the Ghostman server
  connection itself.
- More cascading settings through the same resolver (TLS / insecure);
  the Settings sub-tab and the folder Settings… modal are their home. Auth: OAuth 2.0, digest;
  JWT: RS* / ES* (key files), custom header claims, Postman jwt auth import (still → inherit).
- Examples: jq filter in the example view, examples as mock responses / in docs, examples on folders.
- Keyboard reorder (accessibility): rows reorder by drag and drop only since the ↑ / ↓ buttons are gone —
  add Alt+Up / Alt+Down on a focused row (same `saveOrder` path). Webhook order on the server (needs an
  order endpoint; local for now).
- Response search: regex mode.
- Comments in the raw (JSON) body via Ctrl+/: deliberately NOT supported — comments would be
  sent verbatim and break APIs. Revisit only with an opt-in strip-on-send.
- Cookies; history export / sync. Form-data: duplicate file keys (path storage is per key), files in
  Postman import (still dropped), drag-and-drop of files onto the table.
- Scripts: gm.sendRequest, async / timers, require, collection / global variable scopes; import translation of
  pm.test / pm.expect (kept as [postman] comments for now).
- Updates: macOS (app bundle swap, notarization), arm64 builds in CI, delta updates, an update channel (beta).
- Windows installer: Authenticode code signing (exe + installer; needs a certificate), the installer served from the
  update server / a download page, a winget package, an MSI for company deployments. Linux packages (.deb / AppImage).
- Agent access: a standalone headless binary + personal access tokens (no running app), per-tool permissions /
  a read-only mode, an approval prompt in the app for sends and deletes, tunnel control tools.
- Import: curl paste (next); external $refs, callbacks / webhooks / links, XML body builders, multipart; export.
