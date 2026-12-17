import { createSignal, onMount, Show } from "solid-js";
import { checkLine, installLabel } from "../updateModel";
import { checkNow, refreshUpdateInfo, setAutoCheck, showUpdatePopup, updateInfo } from "../updateStore";

interface Props {
  // Opens the Release notes tab (only when logged in: tabs belong to a project).
  onReleaseNotes?: () => void;
}

// Settings → About: the running version, "Check for updates" (result inline),
// the auto-check toggle and the release notes.
export default function AboutSection(props: Props) {
  const [busy, setBusy] = createSignal(false);
  const [line, setLine] = createSignal<{ text: string; tone: string; available: boolean }>();
  onMount(() => void refreshUpdateInfo());
  const check = async () => {
    setBusy(true);
    const r = await checkNow();
    setBusy(false);
    setLine({ ...checkLine(r), available: r.status === "available" });
  };
  const i = () => updateInfo();
  return (
    <fieldset class="settings-section about">
      <legend>About</legend>
      <div class="about-row">
        <span>Ghostman <strong>{i()?.version ?? "…"}</strong></span>
        <Show when={installLabel(i()?.install_kind)}>
          {(l) => <span class="muted small" title={l().title}>{l().text}</span>}
        </Show>
        <Show when={i()?.dev}><span class="muted small">development build — does not update</span></Show>
        <span class="row-spacer" />
        <button type="button" class="small" disabled={busy() || !i() || i()!.dev} onClick={() => void check()}
          title={i()?.dev ? "Development builds do not update" : undefined}>
          {busy() ? "Checking…" : "Check for updates"}
        </button>
      </div>
      <Show when={line()}>
        {(l) => (
          <p classList={{ "about-check small": true, [l().tone]: true }} role="status">
            {l().text}
            <Show when={l().available}> <button type="button" class="link small" onClick={showUpdatePopup}>Show</button></Show>
          </p>
        )}
      </Show>
      <label class="choice settings-check">
        <input type="checkbox" checked={i()?.auto_check ?? true} disabled={!i() || i()!.dev}
          onChange={(e) => void setAutoCheck(e.currentTarget.checked)} />
        Check for updates automatically (at startup and every 6 hours)
      </label>
      <p class="settings-hint">
        Updates come from {i()?.update_url ?? "the Ghostman update server"} and are verified (checksum and signature) before
        they are installed.{" "}
        <button type="button" class="link small" disabled={!props.onReleaseNotes}
          title={props.onReleaseNotes ? undefined : "Log in to open the release notes"}
          onClick={() => props.onReleaseNotes?.()}>Release notes</button>
      </p>
    </fieldset>
  );
}
