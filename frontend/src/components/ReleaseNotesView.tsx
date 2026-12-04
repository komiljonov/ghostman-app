import { createResource, For, Show } from "solid-js";
import { ListReleases } from "../../wailsjs/go/main/App";
import { releaseDate } from "../updateModel";
import { openLink } from "../updateStore";

// The Release notes tab: every release on the update server, newest first —
// version, date, the notes (Go-rendered, sanitized), the running version marked
// "installed", yanked ones marked.
export default function ReleaseNotesView() {
  const [list, { refetch }] = createResource(ListReleases);
  return (
    <div class="release-notes-view">
      <header class="release-notes-head">
        <h2>Release notes</h2>
        <span class="row-spacer" />
        <button type="button" class="small" onClick={() => void refetch()} disabled={list.loading}>Refresh</button>
      </header>
      <div class="release-notes-scroll">
        <Show when={!list.loading} fallback={<p class="placeholder">Loading…</p>}>
          <Show when={!list()?.error} fallback={<p class="form-error">{list()?.error?.message}</p>}>
            <Show when={(list()?.data ?? []).length > 0} fallback={<p class="placeholder">No releases yet.</p>}>
              <For each={list()?.data ?? []}>
                {(r) => (
                  <article classList={{ "release-entry": true, yanked: r.yanked }}>
                    <div class="release-entry-head">
                      <h3>{r.version}</h3>
                      <span class="muted small">{releaseDate(r.published_at)}</span>
                      <Show when={r.installed}><span class="badge">installed</span></Show>
                      <Show when={r.yanked}><span class="history-badge warn" title="Withdrawn: no longer offered as an update">yanked</span></Show>
                    </div>
                    {/* innerHTML: Go renders the markdown with raw HTML disabled (updater.NotesHTML) */}
                    <div class="release-notes" innerHTML={r.notes_html} onClick={openLink} />
                  </article>
                )}
              </For>
            </Show>
          </Show>
        </Show>
      </div>
    </div>
  );
}
