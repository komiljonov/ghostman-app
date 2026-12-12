# Ghostman

[![Latest release](https://img.shields.io/github/v/release/komiljonov/ghostman-app?label=release&sort=semver)](https://github.com/komiljonov/ghostman-app/releases/latest)
[![Release date](https://img.shields.io/github/release-date/komiljonov/ghostman-app?label=released)](https://github.com/komiljonov/ghostman-app/releases)
[![Release build](https://github.com/komiljonov/ghostman-app/actions/workflows/release.yml/badge.svg)](https://github.com/komiljonov/ghostman-app/actions/workflows/release.yml)
[![Tests](https://github.com/komiljonov/ghostman-app/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/komiljonov/ghostman-app/actions/workflows/test.yml)

A lightweight, fast API client (Postman alternative). This repository is the desktop app,
built with [Wails v2](https://wails.io) (Go backend + SolidJS/TypeScript frontend).

Ghostman is an **online-only client** of the Ghostman server (separate repo): you log in to
a server, and everything shared (teams, projects, requests, ...) lives there. Locally the app
keeps only the session token, response history and similar local-only data.

Current state: login/register/logout against the server, a Server URL setting, teams
(create, rename, delete, members, leave), invitations (invite, revoke, accept, reject),
projects (create, rename, delete, reorder) with per-member and per-project access, plus a
request editor: method, URL, query params, headers and a raw (JSON/Text/XML/custom) or
urlencoded form body; changes autosave; Send shows the response (pretty-printed JSON, headers)
and can be cancelled. Environments hold variables used as `{{KEY}}` anywhere in a request;
the active environment is picked in the top bar (right side); environments are edited in
tabs next to request tabs. **Secret** variables keep their values on this machine only —
they are never sent to the server. `{{KEY}}` tokens are highlighted in the URL, body and the
params/headers/form tables; hovering one shows its value and lets you edit it in place (secrets
after Reveal, saved locally only) or create a missing one in the active environment.
Typing `{{` suggests the project's variables: those of the active environment first (with a value
preview; secrets show a lock), then keys that exist only in other environments (dimmed, "in prod"),
then **generated variables**: `{{$uuid}}`, `{{$timestamp}}` (= `{{$now}}`, unix seconds; `{{$now+3600}}` /
`{{$now-60}}` shift it), `{{$isoTimestamp}}` (UTC), `{{$date}}` (local YYYY-MM-DD), `{{$randomInt}}`
(0–999999) and `{{$randomHex}}` (16 hex chars). They work everywhere `{{variables}}` do and get fresh values
for every send — but, unlike Postman, ONE value per distinct token per send: `{{$uuid}}` in a header and in
the body is the same UUID (handy for correlation ids; `{{$now}}` and `{{$now+60}}` share one clock reading).
An unknown `{{$name}}` is sent literally and named in the response banner. Variable names can't start with
`$`. History shows the generated values in the resolved (as sent) form. Put variables in URL paths as
`{{variables}}` (`/users/{{user_id}}`); a `:id` segment is just text. Values are inserted as typed — URL-encode
path values yourself or in the variable value. (Requests saved with the old `:id` path variables are rewritten
to `{{variables}}` once, automatically, when their project is opened.) **Add missing variables** (the button
at the top of an environment tab) lists every `{{variable}}` the project's requests, folders and scripts use that
the environment doesn't define, and creates the ones you tick — empty, ready to fill in.
Keyboard: Ctrl+Enter (Cmd+Enter on macOS) sends the active request, Ctrl+Tab / Ctrl+Shift+Tab
switch tabs in the focused group, Ctrl+W closes the active tab, Ctrl+\ splits it to the right,
Ctrl+1..9 focuses editor group N. In the sidebar tree: arrow keys select, Enter opens,
Ctrl+E renames, Del deletes, Ctrl+D duplicates a request; folders and requests can also be
dragged to move or reorder them. The URL field and the Params tab stay in sync both ways. Params, headers and form fields have a **Bulk edit** view: one `key:value` per line (Postman's format; everything after the first colon is the value, so JSON values survive; `//key:value` is a disabled row; a space after the colon is part of the value). The choice is remembered per kind for all requests. A raw JSON body can be pretty-printed with **Format** (or Alt+Shift+F in the body editor); `{{variables}}` may stand anywhere, even outside quotes, and are kept exactly as typed; invalid JSON is left alone with a hint naming the line and column. The sidebar is resizable (drag its
edge; double-click to reset). A **jq filter bar** under the response narrows JSON responses (e.g. `.data[] | select(.revenue > 1000)`; ? shows examples); the filter is saved on the request for the whole team, re-applied to new responses, and the filtered result can be copied or saved. HTML responses can be previewed in a sandboxed frame (no scripts); images, audio and video play in Preview, PDFs and other binary data can be saved. In the response: Ctrl+F searches the body,
JSON objects/arrays collapse (gutter, or Collapse All / Expand All), right-click copies, and the
download icon saves the full response (up to 20 MB, even when only 256 KB is shown). Click the
duration for per-hop timing (DNS, connect, waiting, download — one section per redirect); whether
redirects are followed cascades: a request or folder can follow, not follow, use the global value
(Settings, this machine) or inherit from its folder — set in the request's Settings tab or a
folder's Settings…, shared with the team. The **timeout** cascades the same way: a default in
Settings (30 s; 1–600 s, this machine), "Use global", a custom number of seconds, or inherit. It
is the deadline for the whole send, redirects included, and a timed-out request says which limit
it hit ("timed out after 5s (set on folder 'slow-reports')"). The editor splits into **groups**, like VS Code: drag a
tab onto another tab bar to move it, or onto an edge of a group to split there (the preview shows
where it lands; Escape cancels); drag the dividers to resize (double-click → equal). Right-click a
tab for Close / Close Others / Close All, Split Right / Split Down and Move to Group N. Settings has a System / Dark / Light theme. **Scripts**: every request and folder has a pre-request and a post-response script (JavaScript, the Scripts tab / the folder's Settings…). Folder scripts run around every request inside, outer folders first; pre-request scripts run before `{{variables}}` are resolved, so `gm.environment.set("token", …)` applies to that very send. The `gm` API (the `?` next to the editors) reads and sets environment variables (a secret stays on this machine), changes the outgoing request for that send only, reads the response, and signs / hashes with `gm.crypto`; `console.log` output appears in the response's Console tab. Scripts have no network, file or timer access and stop after 2 seconds. **Import** (profile menu → Import…) brings an **OpenAPI** spec (3.0, 3.1, or Swagger 2.0 — JSON or YAML), a Postman collection (Collection v2.0 / v2.1 export) or a Postman environment into the current project; one file picker, the kind is detected from the file. A collection or spec becomes one new folder (delete it to undo; a spec gets one sub-folder per tag and one environment per server with a `BASE_URL` variable — activate one to send), an environment a new environment. For a spec, request bodies without an example are generated from their schemas and optional parameters come in disabled. Path variables (`:id`, `{petId}`) become `{{variables}}`. Postman scripts are imported into the Scripts tabs, translated to `gm.*` where the meaning is the same (`pm.environment` / `pm.collectionVariables` → `gm.environment`, `pm.response.json()`, request headers, `CryptoJS` HMAC / SHA-256 / MD5 …); anything else (e.g. `pm.test`) is kept as `// [postman]` comment lines to rewrite by hand. A report lists everything that was imported, changed (e.g. an unsupported method imported as GET, a script with `[postman]` lines), dropped (collection variables — use Add missing variables, then fill them in) or failed. Secret variable values are not imported — set them locally afterwards.
**Auth** (the request's Auth sub-tab, and a folder's Settings…): Bearer token, Basic auth or an
API key (header or query parameter); "Inherit from parent" uses the nearest folder that sets auth
(or none), "No auth" sends nothing even inside such a folder. Values can use `{{variables}}` —
put credentials in a **secret** variable (`{{API_TOKEN}}`): auth settings themselves are saved on
the server for the whole team, secret values never are. A header or query parameter you write
yourself with the same name (e.g. your own `Authorization` header) wins over the one built from
the Auth settings.
**Tunnels** (the panel at the bottom of the sidebar): create a tunnel, give its URL
(`https://<domain>/h/<slug>`) to the service that calls you, and watch the incoming requests arrive in
its tab every 2 seconds — headers and body (pretty JSON, search, jq), newest first. **Static response**
mode answers every sender with the response you configure (status, headers, body). **Live tunnel** mode
forwards each call through the app to a local server (Target URL, e.g. `http://localhost:8787`; optionally
with the request's path and query appended) and the sender gets YOUR server's response, synchronously.
The mode is shared with the team; the target, "fallback on local failure" and **Pause** are per machine
(each teammate forwards to their own server; pausing is temporary and invisible to teammates). Every live
tunnel you configured connects on its own when the app starts — no tab needs to be open — and reconnects
after drops (1 s → 30 s backoff, at once after sleep or a network change). If your local server is down,
the sender gets `502 ghostman tunnel: <reason>`, or — with "answer with the fallback response" ticked —
the configured response (the server then waits for its 15 s deadline first). While the app is closed or
the tunnel paused, senders get the configured (fallback) response at once. The tab shows the connection
state, the latency (ping every 5 s: now, min / avg / max over 5 minutes, a sparkline, and a good / fair /
poor band from the 30-second average), and each capture shows how it was answered (⇄ tunneled with total
and handler time, → static, ⚠ fallback), the exact response sent, and the measured timings (server and
app clocks, side by side). **Copy as request** turns a captured call into a request you can replay.
**Proxies** (the Proxies section at the bottom of the sidebar, under Tunnels): HTTP, HTTPS or SOCKS5 proxies shared with the team, each
with a bypass list (`localhost, *.internal.corp`). Requests and folders choose one in their Settings
(inherit / use the project's global default from Settings / no proxy / a specific proxy); the timing panel
shows which proxy a hop went through. A proxy's **password is stored only on your machine** — teammates
enter their own; without it, sends go without credentials and say so.
**Form-data bodies** (Body → Form-data): text fields (`{{variables}}` work) and file fields. Choose a
file from your disk; teammates see only its name — the file and where it is on your computer stay on
your machine (a teammate picks their own copy; such a field shows "no file on this machine"). Files are
streamed when sending, so big uploads do not fill memory, and a missing file stops the send with a message
naming the field. History records a file as `[file name, N bytes]`, never its contents.
**History** (profile menu → History) lists every request sent from this computer, newest first,
grouped by day, with search and method / status / project filters; an entry shows the request
as authored and as sent, the response and its timing, and can be restored as a new request. Media responses
(images, audio, video, PDFs, other binary data) are kept too: images and audio/video play right in
the entry, and any stored response can be saved to a file.

The window is laid out Postman-style: a top bar with team and project switchers (their menus
also hold "+ New …" and the team/project settings) and a profile menu (invitations, settings,
log out); a left sidebar with the project's folders & requests;
and a main pane with the request editor tabs. The selected team and project, and each
project's open tabs and editor-group layout (per user), are remembered across restarts.

The sidebar shows the current project's folders and requests: create, rename inline, move
(Move to…, Move up/down) and delete from each row's ⋯ / right-click menu. Clicking a request
opens it in a tab. Folder expand/collapse state is remembered per project.

## Install on Windows

1. Open the [latest release](https://github.com/komiljonov/ghostman-app/releases/latest) and download
   **`Ghostman-Setup-<version>.exe`**.
2. Run it. Windows SmartScreen may say "Windows protected your PC", because the installer is not
   code-signed yet: click **More info → Run anyway**.
3. Click through the wizard. It needs no administrator rights and installs for your user only, into
   `%LOCALAPPDATA%\Programs\Ghostman`, with a Start menu shortcut and (optional, on by default) a desktop
   shortcut. If the WebView2 runtime is missing (rare on Windows 10/11), the installer fetches it.

Updates arrive inside the app (Settings → About), exactly as before: the installed copy updates itself in
place, and "Apps & features" shows the new version.

**Uninstall:** Settings → Apps → Installed apps (or "Apps & features") → Ghostman → Uninstall. It removes
the program, its shortcuts and its "Apps & features" entry, then asks whether to also delete your local
data (history, secret values, session) — **No** is the default, so a later reinstall finds you still signed
in with your history intact.

**Portable alternative:** `ghostman-windows-amd64.exe` from the same release runs as is, from any folder,
without installing. Both use the same local data (`%AppData%\Ghostman`), so switching between them, or
installing after using the portable exe, keeps everything.

Silent install for scripts: `Ghostman-Setup-<version>.exe /S` (same per-user defaults; `/D=<folder>` as the
last argument picks another folder). Silent uninstall: `uninstall.exe /S` keeps the local data;
`uninstall.exe /S /DELETEDATA` deletes it too. Each release also has `Ghostman-Setup-<version>.exe.sig`: an
ed25519 signature (base64) made with the same key as the in-app updates.

## Prerequisites

| Tool | Version | Install |
| --- | --- | --- |
| Go | 1.25+ | https://go.dev/dl/ |
| Node.js | current LTS | https://nodejs.org/ |
| Wails CLI | v2 | `go install github.com/wailsapp/wails/v2/cmd/wails@latest` |
| go-task | v3 | https://taskfile.dev/installation/ (`winget install Task.Task`, `brew install go-task`, `snap install task --classic`) |
| sqlc | 1.3x | https://docs.sqlc.dev/en/latest/overview/install.html (only needed when changing SQL) |
| golangci-lint | v2 | https://golangci-lint.run/welcome/install/ (only needed for `task lint`) |

No C toolchain is needed: SQLite is the pure-Go `modernc.org/sqlite` driver (no CGO).

Platform notes:

- **Windows:** the app renders with Microsoft Edge **WebView2**, which is preinstalled on
  Windows 10 (recent updates) and Windows 11. Nothing else to install.
- **Linux:** Wails needs GTK3 and WebKit2GTK dev packages, e.g. on Debian/Ubuntu
  `sudo apt install build-essential libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config`
  (use `wails build -tags webkit2_41` on distros that only ship webkit2gtk-4.1).

Run `wails doctor` to check your machine.

## Quickstart

```sh
task dev              # hot-reload dev window (also serves http://localhost:34115 for browser devtools)
task build            # production binary for this OS in build/bin/
task build:linux      # Linux amd64 binary, built in Docker (works from Windows too)
```

## Tasks

| Command | What it does |
| --- | --- |
| `task dev` | `wails dev` |
| `task build` | `wails build` for this OS, default server `https://api.ghostman.uz` |
| `task build-installer VERSION=x.y.z` | Windows: the exe AND its setup wizard `build/bin/Ghostman-Setup-<VERSION>.exe` from one build (`wails build -nsis`; needs [NSIS](https://nsis.sourceforge.io/), `makensis` on PATH) |
| `task build:linux` | Linux amd64 binary `build/bin/ghostman-linux-amd64`, built in Docker (`build/linux/Dockerfile`) — from Windows or Linux |
| `task build:linux:native` | the same on a Linux host with `libgtk-3-dev` + `libwebkit2gtk-4.1-dev` |
| `task test` | `go test ./...` + frontend unit tests (vitest) |
| `task lint` | `golangci-lint run ./...` |
| `task frontend:check` | `tsc --noEmit` in `frontend/` (installs deps first if needed) |
| `task sqlc` | regenerate Go from `internal/store/queries/*.sql` (schema = migrations dir) |
| `task migrate:create -- <name>` | new goose SQL migration in `internal/store/migrations/` |
| `task new_release VERSION=x.y.z` | check, tag `v<VERSION>` and push it — CI builds, signs and publishes (see Releasing) |

Migrations are embedded in the binary and applied automatically at startup.

**Linux builds from Windows:** Wails v2 cannot cross-compile to Linux (the app links
WebKitGTK through cgo), so `task build:linux` builds inside a Linux container instead. Linux
`node_modules` and Go caches live in Docker volumes, so your Windows `node_modules` are untouched.
The binary needs WebKitGTK 4.1 at runtime (`libwebkit2gtk-4.1-0`: Ubuntu 22.04+, Debian 12+,
Fedora 39+).

## Server connection

The app needs a running Ghostman server. For development, start it from the server repo
(`task dev`, which also starts its PostgreSQL); it listens on `http://localhost:8080`, the
app's built-in default.

- **Change the server** from the gear icon (top-right on the login, register and main
  screens). The value is stored in the local database and survives restarts. Switching
  servers logs you out.
- **Release builds** (`task build`) default to `https://api.ghostman.uz`; dev builds
  (`task dev`) to `http://localhost:8080`. Another default: `task build SERVER_URL=https://...`
  (sets `main.defaultServerURL` via `-ldflags`). Environment variables and `.env` files are
  never used for this.
- If the server cannot be reached, the app shows a "Cannot reach server" screen with the URL,
  the reason, and an inline field to fix it; wrong credentials are shown under the login form.

## Use with Claude Code

Ghostman can run a local MCP server so a code agent (Claude Code or any MCP client) can work in the
project open in the app. It can browse and edit the folders and requests, manage environments and
proxies, send requests and read history, examples and tunnel captures.

1. Settings → **Agent access (MCP)** → tick **Let code agents use Ghostman**. The server listens on
   `http://127.0.0.1:7411/mcp` (the port can be changed; it never listens on other interfaces).
2. Click **Copy command** and run it in a terminal:

   ```sh
   claude mcp add --transport http ghostman http://127.0.0.1:7411/mcp --header "Authorization: Bearer <token>"
   ```

3. Keep the app open and signed in. The tools act on the project open in the app, and the app's
   views follow what the agent changes.

What an agent can and cannot do:

- It can read, change and **delete** folders, requests, environments, variables, examples and proxies.
  Deletes take effect at once, for the whole team, and there is no confirmation step.
- Its sends run exactly like yours, with **your local secret values**. The response comes back to
  the agent unmasked. They appear in History with an "agent" tag.
- It can never read secret variable values or proxy passwords, and it can never change a
  variable's secret flag. Snippets keep `{{variables}}`, and history entries mask secrets.
- It has no access to projects, teams, members, invitations, your account, the app's settings,
  updates, clearing history, or tunnel control.
- **Regenerate** the token to cut off every agent at once. The old token stops working immediately.
  Turning the switch off stops the server.

## Releasing

**Step-by-step guide: [ReadMeRelease.md](ReadMeRelease.md)** (how to release, fix a failed run, yank).

Versions are strict semver (`1.4.0`). A binary knows its version from `-ldflags`
(`main.appVersion`; `task build VERSION=1.4.0`); without one it is `dev`, which never updates.
`ghostman --version` prints it. Updates always come from `main.updateURL` (default
`https://api.ghostman.uz`, `task build UPDATE_URL=...` for another server) — never from the
server URL chosen in Settings.

### One-time setup

1. **Signing keypair** (ed25519). Run, with a path OUTSIDE this repository:

   ```sh
   go run ./cmd/release-keygen -out ~/ghostman-release.key
   ```

   It writes the private key there (it refuses a path inside a git repo and never
   overwrites) and prints the public key. Paste the public key into
   `internal/updater/pubkey.go` (`ReleasePublicKey`) and commit that. Until it is set, the app
   never offers an update. Key files are in `.gitignore` (`*.key`, `*.pem`, `*release-key*`,
   `*signing-key*`) as a guard — still, never commit one.
2. **GitHub repository secrets and variables** (repository → Settings → Secrets and variables
   → Actions):
   - secret `GHOSTMAN_SIGNING_KEY` — the contents of the private key file.
   - secret `GHOSTMAN_RELEASE_TOKEN` — the server's `RELEASE_TOKEN` (the admin releases bearer token).
   - variable `UPDATE_URL` — `https://api.ghostman.uz`: compiled into the builds as the update
     server, and where the workflow publishes.
   - variable `SERVER_URL` (optional) — the builds' default API server; unset =
     `https://api.ghostman.uz`.
3. Keep a backup of the private key somewhere safe and offline (a password manager).

### Normal flow

1. Release notes: user-facing changes collect under `## Unreleased` at the top of `CHANGELOG.md`
   as they land (markdown; they become the release notes users see in the app). You can also
   write the version's section yourself: `## 1.4.0 — 2026-12-04`.
2. Commit it to `main` and push.
3. `task new_release VERSION=1.4.0`. It refuses unless the tree is clean, you are on `main`
   and not behind `origin`, the version is valid semver, greater than the latest published one
   (asked from the server) and `CHANGELOG.md` has its section — or, without one, entries under
   `## Unreleased`: that heading then becomes `## 1.4.0 — <today>` under a fresh empty
   `## Unreleased`, committed as "release 1.4.0" and pushed to `main` first (a section that
   already exists is used as is; `DRY_RUN=1` shows the rename and changes nothing). Then it
   creates and pushes the tag `v1.4.0` and prints the Actions URL.
4. The tag starts the `release` workflow (`.github/workflows/release.yml`):
   - **build** — Windows (`windows-latest`) and Linux (`ubuntu-22.04`: an older glibc runs on
     more distros; WebKitGTK 4.1, which 22.04+, Debian 12+ and Fedora 39+ have) in parallel,
     from the tag, with the Wails CLI version pinned in `go.mod`. Each runs the built binary
     with `--version` (it must print the tag's version) and uploads it as an artifact
     (`ghostman-<os>-<arch>`). One OS failing never stops the other.
   - **publish** — runs when at least one build succeeded: `go run ./cmd/release --ci` signs
     every `ghostman-<os>-<arch>[.exe]` and uploads them in ONE call, with the changelog
     section as the notes. The run's summary page lists, per platform, published / already
     published / not built (and why).
   - **GitHub Release** — the same job then mirrors the update server's release to a GitHub
     Release on the tag (`cmd/release mirror`): the server's bytes, verified with the app's public
     key, plus `SHA256SUMS`, with the server's notes. The server stays the source of truth (a
     re-run rebuilds every OS, and a rebuild is not byte-identical, so GitHub never gets the run's
     own files). Add-only as well: attached files are left alone, `SHA256SUMS` is refreshed. A
     version older than the newest one on the server never takes GitHub's "Latest" badge.
     Downloads from GitHub are for manual installs (Linux: `chmod +x ghostman-linux-amd64`);
     installed apps update from the server.
5. Check: the in-app Release notes (or `GET https://api.ghostman.uz/api/v1/releases`) list the
   version with both platforms, and the repository's Releases page has it.

`DRY_RUN=1` only runs the checks. `LOCAL=1` builds this OS here and publishes it (no CI) — the
same signing and upload, with `GHOSTMAN_SIGNING_KEY` (contents or a path) and
`GHOSTMAN_RELEASE_TOKEN` in your environment.

Publishing is **add-only**: re-running for an existing version uploads only the assets that are
missing (`published` / `skipped` are printed), so a failed CI leg can be re-run, and a
published file is never replaced. To ship a fix, release a new version.

### Adding a missing OS

When one build failed (say Linux), the other OS is still published and the run's summary shows
"linux/amd64 — not built" plus a warning. Fix the cause on `main`, then **Actions → release →
Run workflow** with `version` = the same version (no `v`; or `gh workflow run release.yml -f
version=1.4.0`). It rebuilds from the existing tag `v1.4.0` with the workflow from `main`, and
publish adds only Linux — Windows is reported "already published" and left untouched. The
GitHub Release gets the Linux file the same way. The same manual run also creates a GitHub
Release that is missing for a version that is already on the server.

The re-run builds the TAG's code: a fix that needs a code change (not a workflow / runner fix)
cannot go into that version — release a new one. Runs for one version queue up, they never
race.

### When publishing fails

The publish job is red and its summary says **Failed:** with the reason, then "Nothing was
published" — every check runs before the upload and the upload is one all-or-nothing request,
so a failed run leaves the server as it was. Typical reasons:

- `CHANGELOG.md has no section for X` — the tag points at a commit without one (tags made
  by hand; `task new_release` checks it). Delete the tag, add the section, release again.
- `X is yanked — it takes no new assets` — publish a new version.
- `the server refused the release (401)` — `GHOSTMAN_RELEASE_TOKEN` does not match the server.
- `the release upload got 502 from something other than the Ghostman server (…)` — the reverse proxy
  did not hand the upload to the Ghostman server: `/api/v1/admin/releases` must be proxied to it, with
  `client_max_body_size 300m;` and `proxy_request_buffering off;` (server README).
- `GHOSTMAN_SIGNING_KEY …` — the secret is missing or not a key.
- No build succeeded — nothing to publish; see the build jobs.

After fixing a secret or the server, re-run the failed jobs (or Run workflow with the version).

### Yanking

```sh
curl -X DELETE -H "Authorization: Bearer $GHOSTMAN_RELEASE_TOKEN" \
  https://api.ghostman.uz/api/v1/admin/releases/1.4.0
```

A yanked version is no longer offered (clients move on to the latest non-yanked one); the
in-app Release notes still list it, marked "yanked". Installed copies are not touched —
release a newer version to move them on (the app never downgrades).

### In the app

At startup and every 6 hours (Settings → About can turn this off) the app asks the update
server for the latest release for its OS/arch. A newer one that was not skipped shows a card
in the bottom-right corner; network errors are only logged. "Update now" downloads with
progress, verifies the SHA-256 AND the ed25519 signature, and swaps the executable in place,
keeping the previous one as `<exe>.old`; "Restart now" saves open tabs through the normal quit
path and relaunches. If the executable's folder is not writable, the card offers the download
instead. A release without an asset for this OS/arch is simply not offered.

### If the private key is lost or leaked

- **Lost:** no new release can be signed for the installed apps — they verify against the
  public key compiled into them. Generate a new keypair, put the new public key in
  `pubkey.go`, and ship a release; every user has to install that one MANUALLY (download it),
  after which updates work again.
- **Leaked:** whoever has it can sign binaries the apps would accept (publishing still needs
  the release token). Rotate the release token on the server at once, then proceed as for a
  lost key — the old public key stops being trusted only once users manually install a build
  with the new one.

## Data location

The SQLite database lives at `%AppData%\Ghostman\ghostman.db` on Windows and
`~/.config/Ghostman/ghostman.db` on Linux (`$XDG_CONFIG_HOME` respected).
Set `GHOSTMAN_DB=/path/to/file.db` to use a different file (handy for development).
The Windows installer does not move it: installed and portable copies share it, and uninstalling keeps it
unless you choose to delete it.

## Project layout

```
main.go, app.go      Wails bootstrap and the App struct bound to the frontend
internal/engine/     HTTP request engine
internal/store/      SQLite + goose migrations + sqlc-generated queries
frontend/            Vite + SolidJS + TypeScript (view layer only)
frontend/wailsjs/    TS bindings generated by Wails — committed, do not edit
build/               Wails platform assets (icons, manifests); build/bin/ is output
```

See [CLAUDE.md](CLAUDE.md) for the architectural rules.

## History and secrets

History is **local only**: it lives in the SQLite file above and is never sent to the server or
synced. Each entry stores the request twice: in **template** form (as authored, `{{vars}}`
unresolved) and in **resolved** form (as sent). The resolved form **includes secret variable
values on purpose** — it is what was actually sent, which is what you need when debugging. So
the database file holds secrets in plain text; treat it like any local credential store.
To remove them: Settings → History → Clear (the space is freed on disk right away). Logs never
contain resolved URLs, headers or secret values.

**Code snippets** ("</>" next to Send, "Copy as curl" in the menus) are built on this machine and only go
where you paste them. With "Resolved values" (the default) they contain the real values — secret variables and
a freshly signed JWT included; the panel says "includes secret values". "Keep {{variables}}" shows the
template form instead.

**Saved response examples are the opposite: they SYNC.** "Save as example" uploads the response as
received (status, headers, body — up to 1 MB) to the server, where everyone on the project sees it. A
response can contain real tokens the API returned; the save dialog says so, and nothing is scrubbed
automatically — check the body before saving. Examples are listed in the request's Examples tab and
under the request in the sidebar tree (a chevron appears once it has any); a History entry can be saved
as an example of its request too, from its row's menu.

**Auth-field memory** (choosing Bearer / Basic / API key / JWT on a request or folder whose fields are
empty fills in the last values you saved for that type in the project) is local too: the remembered
values live in the `auth_defaults` table of the same file, may be literal tokens or passwords, are
never synced to the server or teammates, and are never logged.

**JWT auth** is the exception inside the exception: the token signed at send time is stored in
the resolved form (it is what was sent), but the resolved JWT **secret** is never stored, logged
or shown — history keeps the auth config as authored (e.g. `{{JWT_SECRET}}`) plus the token.
A JWT whose secret variable has no value on this machine is not signed at all: the send stops and
names the variable.

Retention (Settings → History): at most 100 / 500 / **1,000** / 5,000 entries or unlimited
(oldest pruned after each send), and responses stored up to 1 MB / **10 MB** / 50 MB or whole
(bigger ones keep their first part, marked truncated). A response is held in memory up to
max(20 MB, that setting) while it downloads; with **Unlimited**, a huge response is held in
memory completely.

## Debugging

- **Frontend:** in `task dev`, right-click → Inspect in the app window, or open
  http://localhost:34115 in a browser (bound Go methods work there too).
- **Go side (VS Code, needs the Go extension + Delve — it offers to install `dlv`):** run the **"Ghostman: debug Go (built frontend)"** launch config.
  It builds the frontend once (`npm run build`), then starts the app under Delve with
  `-tags dev`, serving `frontend/dist` from disk. Breakpoints work in `app.go` and
  `internal/`. Frontend changes need a restart in this mode — use `task dev` when you want
  hot reload and don't need Go breakpoints. (Attaching Delve to the process `wails dev`
  spawns is possible but fragile, since it's rebuilt on every Go change.)
- Go logs are `log/slog` text lines on stderr (visible in the `task dev` terminal).
