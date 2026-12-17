# Releasing a new Ghostman version

The short version:

```sh
# 1. the notes are under "## Unreleased" in CHANGELOG.md (on main, pushed)
# 2. check, then release
task new_release VERSION=1.1.0 DRY_RUN=1
task new_release VERSION=1.1.0
# 3. watch the run on GitHub → Actions → release
```

That's it. CI builds Windows and Linux, signs them, publishes them to the update server
(api.ghostman.uz), and creates the GitHub Release. Installed apps see the new version within 6
hours (or at their next start) and offer it in the update popup.

## Step by step

### 1. Pick the version

Versions are `MAJOR.MINOR.PATCH`, no `v`, no suffixes (`1.1.0`, not `v1.1.0` or `1.1.0-beta`).
It must be greater than the latest published version. Usual meaning:

- `1.0.1`: fixes only
- `1.1.0`: new features
- `2.0.0`: breaking changes (old data or servers no longer work)

### 2. Check the release notes

Every change users can see adds a line under `## Unreleased` at the top of `CHANGELOG.md` when it
lands, so the notes are usually already written:

```markdown
## Unreleased

- **Cookies**: responses' cookies are kept per environment.
- Faster startup on large projects.
- Fixed: the timing panel showed "—" for reused connections.
```

- The text becomes the release notes: in the app's update popup, in Settings → About →
  Release notes, and on the GitHub Release. Markdown works; HTML is stripped.
- Write for users, not for developers.

Edit them if needed, commit to `main` and push. The release renames `## Unreleased` to
`## 1.1.0 — <today>` for you (step 4). You can also write the section yourself:
`## 1.1.0 — 2026-12-20` (exactly that form, an em dash `—`); a section that exists is used as is.

### 3. Dry run

```sh
task new_release VERSION=1.1.0 DRY_RUN=1
```

It checks everything and changes nothing:

```
Release 1.1.0 — checks:
  [ok  ] clean working tree
  [ok  ] on main, up to date with origin
  [ok  ] newer than the latest published (1.0.0)
  [ok  ] CHANGELOG.md: "## Unreleased" becomes "## 1.1.0 — 2026-12-20"
DRY RUN — would rename "## Unreleased" to "## 1.1.0 — 2026-12-20" in CHANGELOG.md (a fresh empty "## Unreleased" above it),
  commit it as "release 1.1.0" and push main, then create and push tag v1.1.0.
```

(With your own `## 1.1.0` section the line reads `CHANGELOG.md has a section for 1.1.0` and
only the tag is mentioned.)

If any line says `FAIL`, fix that first. Common fixes:

| Check fails | Fix |
| --- | --- |
| clean working tree | commit or stash your changes |
| on main, up to date with origin | `git checkout main && git pull` (and push anything you committed) |
| newer than the latest published | pick a higher version |
| CHANGELOG.md has no section … and "## Unreleased" has no entries | add the notes under `## Unreleased` (step 2), commit, push |

### 4. Release

```sh
task new_release VERSION=1.1.0
```

It runs the same checks, renames `## Unreleased` (if needed) and commits + pushes that as
"release 1.1.0", then creates the tag `v1.1.0`, pushes it, and prints the Actions link.
The tag starts the `release` workflow. Nothing else to do; never create `v*` tags by hand.

### 5. Watch it

GitHub → **Actions** → **release** → the run for `v1.1.0` (about 5 minutes):

1. **Version**: checks the version.
2. **Build windows/amd64** and **Build linux/amd64**: in parallel. Each one checks that the
   binary reports the right version. Windows also packages that same exe into the setup wizard
   `Ghostman-Setup-<version>.exe`.
3. **Publish**: signs the builds, uploads them to the update server, then creates the GitHub
   Release and attaches the Windows installer to it (GitHub only, see "The Windows installer").

Open the run's **Summary** page. For each platform it shows ✅ published, ⏭️ already published,
or ❌ not built. Below that, **Windows installer** lists `Ghostman-Setup-<version>.exe` with its size
and SHA-256, or says why it was not attached.

### 6. Check

- GitHub → **Releases**: "Ghostman 1.1.0" with `ghostman-windows-amd64.exe`,
  `ghostman-linux-amd64`, `Ghostman-Setup-1.1.0.exe`, `Ghostman-Setup-1.1.0.exe.sig` and `SHA256SUMS`,
  marked Latest.
- The update server: `curl https://api.ghostman.uz/api/v1/releases` lists 1.1.0 with windows and
  linux.
- In an installed older Ghostman: Settings → About → **Check for updates** says
  "Ghostman 1.1.0 is available."

## When something goes wrong

### One OS failed to build (the other one was published)

The run shows the failed build in red, and the Summary shows `❌ linux/amd64 not built`.
Windows users already get the update; Linux users simply stay on the previous version for now.

1. Open the failed build job and read the error.
2. Fix the cause **on `main`**. This only works for workflow or runner problems (a missing
   package, a changed runner image). A bug in the app's code can't go into the same version:
   release a new version instead.
3. Re-run for the same version: GitHub → Actions → **release** → **Run workflow** → version
   `1.1.0` (no `v`). Or from a terminal:

   ```sh
   gh workflow run release.yml -f version=1.1.0
   ```

It rebuilds both OSes from the tag, publishes only the missing one, and attaches it to the
GitHub Release. Windows is reported "already published" and left untouched.

### Publish failed (red Publish job)

Nothing was published, because the upload is all or nothing. The Summary says **Failed:** with
the reason:

| Message | What to do |
| --- | --- |
| `CHANGELOG.md has no section for 1.1.0` | The tag was made without notes. Delete the tag (`git push origin :refs/tags/v1.1.0` and `git tag -d v1.1.0`), add the section, then `task new_release` again. |
| `the server refused the release (401)` | The GitHub secret `GHOSTMAN_RELEASE_TOKEN` doesn't match the server's `RELEASE_TOKEN`. Fix the secret, then re-run the failed job. |
| `GHOSTMAN_SIGNING_KEY …` | The secret is missing or isn't the key. Fix it, then re-run the failed job. |
| `… got 502 from something other than the Ghostman server` | The server's nginx doesn't route `/api/v1/admin/releases` to Ghostman (port 8081), or the upload limit is too low. Fix `/etc/nginx/sites-available/ghostman`, then re-run the failed job. |
| `… is yanked` | That version was withdrawn. Release a new version. |

"Re-run the failed job": open the run → **Re-run jobs** → **Re-run failed jobs**. It reuses the
builds.

### The GitHub Release step failed, but the server publish worked

Apps already get the update. Fix the cause, then run the workflow by hand with the same version
(see "One OS failed to build" above). The server part reports "Nothing to add", and the GitHub
Release is created or completed.

### The Windows installer is missing from the GitHub Release

The Summary's **Windows installer** part says why:

| It says | What happened / what to do |
| --- | --- |
| `… was not built` | The NSIS step failed: the Windows build job has a "No Windows installer" warning and the log. The exe was published anyway (updates are unaffected). Fix the cause on `main`; the next version gets an installer. |
| `… not the published one` | A re-run: Windows was published by an earlier run, and a rebuilt exe is never byte-identical, so this run's installer would not contain the published binary. It is deliberately not attached. The next version gets one. |
| `… not published on the update server` | Windows itself was not published for this version. |

## The Windows installer

`Ghostman-Setup-<version>.exe` is a per-user setup wizard (no admin prompt) made with NSIS from
`build/windows/installer/project.nsi`. It is **only on the GitHub Release**: never uploaded to the update
server, never downloaded by the in-app updater (updates stay the signed bare exe). It contains exactly
the exe that was published: the Windows job builds once (`wails build -nsis`) and the publish job attaches
the installer only after checking its exe is byte-identical to the update server's. It gets a detached
ed25519 signature, `Ghostman-Setup-<version>.exe.sig` (base64, the same key as updates), and a line in
`SHA256SUMS`. It is **not Authenticode-signed** (no certificate yet), so SmartScreen warns; the workflow
and `project.nsi` mark where signing would go.

**Build it locally** (Windows): install [NSIS](https://nsis.sourceforge.io/Download) 3.x and put its folder
(`C:\Program Files (x86)\NSIS`) on PATH, then

```sh
task build-installer VERSION=1.1.0     # → build/bin/ghostman.exe + build/bin/Ghostman-Setup-1.1.0.exe
```

It needs a real version (a `dev` build has no installer: the version shown in "Apps & features" is read from
the exe itself). `wails build -nsis` regenerates `build/windows/installer/wails_tools.nsh` every time (not
tracked — never edit it); all our changes are in `project.nsi`.

**Checked automatically:** the `installer` workflow (on changes to the installer files, or Actions →
installer → Run workflow) builds it and drives it silently on a Windows runner: fresh install, install over
it, a running Ghostman blocking both, uninstall keeping / deleting data, reinstall, the app updating its
"Apps & features" version.

**Checked by hand** when the installer changes (the wizard's pages can't be clicked in CI), on a Windows
account without admin rights:

1. Run the installer: no UAC prompt; pages welcome → folder → progress → finish, the finish page has
   "Launch Ghostman" and "Create a desktop shortcut", both ticked.
2. Start Ghostman from the Start menu; Settings → About says "Installed".
3. Run the installer while Ghostman runs: "Ghostman is running … Retry / Cancel"; it never closes the app.
4. Install over an older version: same folder, one "Apps & features" entry, shortcuts still there.
5. Update in the app (Settings → About), restart: "Apps & features" shows the new version.
6. Uninstall from "Apps & features", answer **No** to "Also delete local data": reinstall and you are still
   signed in with your history. Uninstall again with **Yes**: `%AppData%\Ghostman` is gone.

## Withdrawing a bad release (yank)

A yanked version is no longer offered as an update. Apps that already installed it keep it, so
the real fix is a new version with a higher number. The app never downgrades.

```sh
curl -X DELETE -H "Authorization: Bearer <RELEASE_TOKEN>" \
  https://api.ghostman.uz/api/v1/admin/releases/1.1.0
```

`RELEASE_TOKEN` is in the server repo's `.env` (the same value as the GitHub secret
`GHOSTMAN_RELEASE_TOKEN`). The in-app Release notes keep listing the version, marked "yanked".

A yank doesn't touch GitHub. Edit the GitHub Release yourself: mark it as a pre-release, or
delete it, and set the previous one as Latest.

## Releasing without CI (emergency)

If GitHub Actions is down, you can build and publish **this computer's OS** yourself:

```sh
# Bash
export GHOSTMAN_SIGNING_KEY=/path/to/private-keys/ghostman   # the key file (or its contents)
export GHOSTMAN_RELEASE_TOKEN=<RELEASE_TOKEN>
task new_release VERSION=1.1.0 LOCAL=1
```

```powershell
# PowerShell
$env:GHOSTMAN_SIGNING_KEY = "C:\path\to\private-keys\ghostman"
$env:GHOSTMAN_RELEASE_TOKEN = "<RELEASE_TOKEN>"
task new_release VERSION=1.1.0 LOCAL=1
```

This publishes only to the update server, and only for your OS. To add the other OS and the
GitHub Release later, run the workflow by hand with the same version.

## Rules

- **Never commit the private key.** It lives outside the repo (`private-keys/ghostman`), and as
  the GitHub secret `GHOSTMAN_SIGNING_KEY`. Keep a backup somewhere safe.
  - **If it's lost:** installed apps can't verify new releases any more. Generate a new key pair
    (`go run ./cmd/release-keygen -out <path outside the repo>`), put the new public key in
    `internal/updater/pubkey.go`, update the secret, and release. Every user has to install that
    release manually, once.
  - **If it leaks:** change the server's `RELEASE_TOKEN` (and the secret) right away, then do the
    same as for a lost key.
- **Published files are never replaced.** A re-run only adds what's missing. To fix a release,
  publish a new version.
- **Never delete or move a tag that was already published.** The tag is what the release was
  built from.
- Unversioned builds (`task build`, `task dev`) report version `dev` and never update.
  `task build VERSION=1.1.0` makes a versioned local build, but only CI builds are published.

## Where things are

| What | Where |
| --- | --- |
| Release notes | `CHANGELOG.md` |
| The release workflow | `.github/workflows/release.yml` |
| The Windows installer (NSIS script, smoke test) | `build/windows/installer/project.nsi`, `.github/workflows/installer.yml` |
| Release tool (checks, signing, upload, GitHub copy) | `cmd/release/` |
| Key pair generator | `cmd/release-keygen/` |
| Public key compiled into the app | `internal/updater/pubkey.go` |
| Secrets (signing key, release token) | GitHub → Settings → Secrets and variables → Actions |
| Update server setting | the repository variable `UPDATE_URL` (`https://api.ghostman.uz`) |
| More detail | README.md → "Releasing" |
