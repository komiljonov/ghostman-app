import { createSignal, For, onMount, Show } from "solid-js";
import { GetSettings, SetServerURL } from "../../wailsjs/go/main/App";
import { authState, setAuthState } from "../authStore";
import FormError from "./FormError";
import HistorySettings from "./HistorySettings";
import AboutSection from "./AboutSection";
import AgentAccessSection from "./AgentAccessSection";
import { setThemePref, themePref } from "../themeStore";
import { asPref } from "../theme";
import { redirectDefault, setRedirectDefault } from "../redirectDefault";
import { chooseGlobalProxy, proxies, proxiesLoaded, proxyGlobal } from "../proxyStore";
import { globalChoice } from "../proxySettings";
import { setTimeoutDefault, timeoutDefault } from "../timeoutDefault";
import { parseSeconds, TIMEOUT_MAX_SECONDS, TIMEOUT_MIN_SECONDS } from "../timeoutSettings";

interface Props {
  onClose: () => void;
  onReleaseNotes?: () => void;
  // "agent": opened from the top-bar indicator — that section scrolls into view.
  section?: "agent";
}

export default function SettingsModal(props: Props) {
  const [proxyError, setProxyError] = createSignal<string>();
  const [themeError, setThemeError] = createSignal<string>();
  const [redirectError, setRedirectError] = createSignal<string>();
  const [timeoutText, setTimeoutText] = createSignal(String(timeoutDefault()));
  const [timeoutError, setTimeoutError] = createSignal<string>();
  // Applied on Enter / blur, like the other settings here (right away, local).
  const commitTimeout = () => {
    const r = parseSeconds(timeoutText());
    if ("error" in r) {
      setTimeoutError(`${r.error} — not saved.`);
      return;
    }
    setTimeoutError(undefined);
    void setTimeoutDefault(r.seconds).then((err) => {
      setTimeoutError(err?.message);
      if (err) setTimeoutText(String(timeoutDefault()));
    });
  };
  const [original, setOriginal] = createSignal("");
  const [url, setUrl] = createSignal("");
  const [confirming, setConfirming] = createSignal(false);
  const [pending, setPending] = createSignal(false);
  const [error, setError] = createSignal<string>();

  let form: HTMLFormElement | undefined;

  onMount(async () => {
    // Logged in, the dialog opens at its top; the Server URL field (far below)
    // takes the focus only when logged out, where it is what people come for.
    if (loggedIn()) form?.focus({ preventScroll: true });
    const settings = await GetSettings();
    setOriginal(settings.serverUrl);
    setUrl(settings.serverUrl);
  });

  const loggedIn = () => authState().state === "logged_in";
  const changed = () => url().trim() !== original();

  const apply = async () => {
    setPending(true);
    setError(undefined);
    try {
      const result = await SetServerURL(url());
      setAuthState(result.state);
      if (result.error) {
        setError(result.error.message);
        setConfirming(false);
        return;
      }
      props.onClose();
    } finally {
      setPending(false);
    }
  };

  const save = (e: SubmitEvent) => {
    e.preventDefault();
    if (pending()) return;
    if (!changed()) {
      props.onClose();
      return;
    }
    if (loggedIn() && !confirming()) {
      setConfirming(true);
      return;
    }
    void apply();
  };

  return (
    <div class="modal-backdrop" onClick={(e) => e.target === e.currentTarget && props.onClose()}>
      <form class="modal" role="dialog" aria-modal="true" aria-labelledby="settings-title" onSubmit={save} tabIndex={-1} ref={form}
        onKeyDown={(e) => e.key === "Escape" && props.onClose()}>
        <h2 id="settings-title">Settings</h2>
        <label class="field">
          <span>Theme</span>
          <select aria-label="Theme" value={themePref()} onChange={(e) => {
            const v = asPref(e.currentTarget.value);
            void setThemePref(v).then((err) => setThemeError(err));
          }}>
            <option value="system">System</option>
            <option value="dark">Dark</option>
            <option value="light">Light</option>
          </select>
        </label>
        <FormError message={themeError()} />
        <label class="choice settings-check">
          <input type="checkbox" checked={redirectDefault()}
            onChange={(e) => void setRedirectDefault(e.currentTarget.checked).then((err) => setRedirectError(err?.message))} />
          Follow redirects (global setting)
        </label>
        <p class="settings-hint">
          Used by requests and folders set to “Use global”, and wherever “Inherit” reaches the top.
          On this machine only; applies right away.
        </p>
        <FormError message={redirectError()} />
        <label class="field">
          <span>Default request timeout (seconds)</span>
          <input type="number" aria-label="Default request timeout in seconds" class="settings-number"
            min={TIMEOUT_MIN_SECONDS} max={TIMEOUT_MAX_SECONDS} step={1} value={timeoutText()}
            onInput={(e) => setTimeoutText(e.currentTarget.value)}
            onChange={commitTimeout}
            onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); commitTimeout(); } }} />
        </label>
        <p class="settings-hint">
          {TIMEOUT_MIN_SECONDS}–{TIMEOUT_MAX_SECONDS}. The deadline for a whole send, redirects included, for requests and
          folders set to “Use global” and wherever “Inherit” reaches the top. On this machine only; applies right away.
        </p>
        <FormError message={timeoutError()} />
        <label class="field">
          <span>Proxy (global default for this project)</span>
          <select aria-label="Global proxy" disabled={!proxiesLoaded()}
            title={proxiesLoaded() ? undefined : "Open a project to choose its proxy"}
            value={globalChoice(proxyGlobal(), proxies())}
            onChange={(e) => void chooseGlobalProxy(e.currentTarget.value).then(setProxyError)}>
            <option value="none">No proxy</option>
            <For each={proxies()}>{(p) => <option value={p.id}>{p.name}</option>}</For>
          </select>
        </label>
        <p class="settings-hint">
          Used by requests and folders set to “Use global”, and wherever “Inherit” reaches the top. Per project,
          on this machine only. Proxies are managed in the sidebar’s Proxies section.
        </p>
        <FormError message={proxyError()} />
        <HistorySettings />
        <AgentAccessSection focus={props.section === "agent"} />
        <label class="field">
          <span>Server URL</span>
          <input type="text" spellcheck={false} autofocus={!loggedIn()} value={url()} disabled={confirming()}
            onInput={(e) => {
              setUrl(e.currentTarget.value);
              setError(undefined);
            }} />
        </label>
        <FormError message={error()} />
        <AboutSection onReleaseNotes={props.onReleaseNotes} />
        <Show when={confirming()}>
          <p class="warning" role="alert">
            Changing the server will log you out. Continue?
          </p>
        </Show>
        <div class="modal-actions">
          <button type="button" onClick={() => (confirming() ? setConfirming(false) : props.onClose())}>
            {confirming() ? "Back" : "Cancel"}
          </button>
          <button class={confirming() ? "danger" : "primary"} type="submit" disabled={pending()}>
            {pending() ? "Saving…" : confirming() ? "Log out and switch" : "Save"}
          </button>
        </div>
      </form>
    </div>
  );
}
