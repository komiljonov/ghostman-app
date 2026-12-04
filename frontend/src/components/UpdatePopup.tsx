import { Match, Show, Switch } from "solid-js";
import { progressFraction, progressText } from "../updateModel";
import {
  cancelUpdate, hideUpdatePopup, openLink, openURL, restartNow, skipVersion, updateAvailable, updateManualURL, updateMessage,
  updateNow, updatePhase, updatePopupOpen, updateProgress,
} from "../updateStore";

// The update card: bottom-right, NOT a modal (the app stays usable). Offer →
// downloading (progress, cancel) → installed (Restart now / On next launch), or
// manual (can't update itself here: open the download) / error / cancelled.
// The notes are Go-rendered, sanitized HTML; links open in the system browser.
export default function UpdatePopup() {
  const r = () => updateAvailable();
  return (
    <Show when={updatePopupOpen() && r()}>
      <aside class="update-popup" role="dialog" aria-label="Update available" aria-modal="false">
        <header class="update-popup-head">
          <strong>Ghostman {r()!.version} is available</strong>
          <button type="button" class="icon-button" aria-label="Close" title="Later" disabled={updatePhase() === "downloading"}
            onClick={hideUpdatePopup}>×</button>
        </header>
        <Show when={updatePhase() === "offer"}>
          {/* innerHTML: Go renders the markdown with raw HTML disabled (updater.NotesHTML) */}
          <div class="update-notes release-notes" innerHTML={r()!.notes_html} onClick={openLink} />
        </Show>
        <Switch>
          <Match when={updatePhase() === "offer"}>
            <div class="update-actions">
              <button type="button" class="link small" onClick={() => void skipVersion()}>Skip this version</button>
              <span class="row-spacer" />
              <button type="button" class="small" onClick={hideUpdatePopup}>Later</button>
              <button type="button" class="primary small" onClick={() => void updateNow()}>Update now</button>
            </div>
          </Match>
          <Match when={updatePhase() === "downloading"}>
            <div class="update-progress" role="progressbar" aria-valuemin={0} aria-valuemax={100}
              aria-valuenow={Math.round(progressFraction(updateProgress().done, updateProgress().total) * 100)}>
              <span style={{ width: `${progressFraction(updateProgress().done, updateProgress().total) * 100}%` }} />
            </div>
            <div class="update-actions">
              <span class="muted small">Downloading… {progressText(updateProgress().done, updateProgress().total)}</span>
              <span class="row-spacer" />
              <button type="button" class="small" onClick={cancelUpdate}>Cancel</button>
            </div>
          </Match>
          <Match when={updatePhase() === "installed"}>
            <p class="small">{updateMessage()}</p>
            <div class="update-actions">
              <span class="row-spacer" />
              <button type="button" class="small" onClick={hideUpdatePopup}>On next launch</button>
              <button type="button" class="primary small" onClick={restartNow}>Restart now</button>
            </div>
          </Match>
          <Match when={updatePhase() === "manual"}>
            <p class="small">{updateMessage()}</p>
            <div class="update-actions">
              <span class="row-spacer" />
              <button type="button" class="small" onClick={hideUpdatePopup}>Later</button>
              <button type="button" class="primary small" disabled={!updateManualURL()} onClick={() => openURL(updateManualURL()!)}>Download</button>
            </div>
          </Match>
          <Match when={true}>
            <p classList={{ small: true, "form-error": updatePhase() === "error" }} role="alert">{updateMessage()}</p>
            <div class="update-actions">
              <span class="row-spacer" />
              <button type="button" class="small" onClick={hideUpdatePopup}>Close</button>
              <button type="button" class="primary small" onClick={() => void updateNow()}>Try again</button>
            </div>
          </Match>
        </Switch>
      </aside>
    </Show>
  );
}
