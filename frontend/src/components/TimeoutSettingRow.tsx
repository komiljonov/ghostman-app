import { createEffect, createSignal, For, Show } from "solid-js";
import { timeoutDefault } from "../timeoutDefault";
import {
  choiceToSave, describeTimeout, effectiveTimeout, parseSeconds, shownTimeout, TimeoutMode, timeoutOptions,
  TIMEOUT_MAX_SECONDS, TIMEOUT_MIN_SECONDS,
} from "../timeoutSettings";
import { resolveTimeoutParent } from "../settingsResolver";
import { currentTree } from "../treeStore";
import type { NodeTimeout } from "../tree";

interface Props {
  nodeId: string; // the request or folder (labels resolve from it)
  value: NodeTimeout; // its own setting (stored, or the modal's unsaved choice)
  onChange: (next: NodeTimeout) => void;
  radioName: string;
  disabled?: boolean;
}

// The Timeout row of a request's Settings tab and a folder's Settings… modal:
// Inherit (live: what it resolves to, and from where) · Use global · Custom
// (whole seconds, 1–600; stored as ms). The seconds field commits on Enter / blur;
// an invalid value is not saved and says why.
export default function TimeoutSettingRow(props: Props) {
  const shown = () => shownTimeout(props.value);
  const options = () => timeoutOptions(currentTree(), props.nodeId, timeoutDefault());
  const preview = () => describeTimeout(effectiveTimeout(currentTree(), props.nodeId, timeoutDefault(), props.value));
  const parentMs = () => resolveTimeoutParent(currentTree(), props.nodeId, timeoutDefault())?.ms ?? timeoutDefault() * 1000;

  // The field's text: follows the stored value unless the user is typing.
  const [text, setText] = createSignal("");
  const [error, setError] = createSignal<string>();
  let input: HTMLInputElement | undefined;
  createEffect(() => {
    const s = shown();
    if (document.activeElement === input) return;
    setText(String(s.seconds ?? Math.round(parentMs() / 1000)));
    setError(undefined);
  });

  const choose = (mode: TimeoutMode) => {
    const typed = parseSeconds(text());
    props.onChange(choiceToSave(mode, "seconds" in typed ? typed.seconds : null, parentMs()));
  };
  const commit = () => {
    const r = parseSeconds(text());
    if ("error" in r) {
      setError(r.error);
      return;
    }
    setError(undefined);
    const next = choiceToSave("custom", r.seconds, parentMs());
    if (shown().mode !== "custom" || shown().seconds !== r.seconds) props.onChange(next);
  };

  return (
    <fieldset class="request-setting timeout-setting" disabled={props.disabled}>
      <legend>Timeout</legend>
      <For each={options()}>
        {(o) => (
          <label class="choice">
            <input type="radio" name={props.radioName} value={o.mode} checked={shown().mode === o.mode}
              onChange={() => choose(o.mode)} />
            {o.label}
            <Show when={o.mode === "custom"}>
              <input ref={input} type="number" class="timeout-seconds" aria-label="Timeout in seconds"
                min={TIMEOUT_MIN_SECONDS} max={TIMEOUT_MAX_SECONDS} step={1}
                disabled={shown().mode !== "custom"}
                title={shown().mode !== "custom" ? "Choose Custom to set a timeout here" : undefined}
                value={text()}
                onInput={(e) => setText(e.currentTarget.value)}
                onChange={commit}
                onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); commit(); } }} />
              <span class="timeout-unit">seconds</span>
            </Show>
          </label>
        )}
      </For>
      <Show when={error()}>
        <p class="request-setting-hint warn-text">{error()} — not saved.</p>
      </Show>
      <p class="request-setting-hint">
        Effective: <strong>{preview()}</strong>, for the whole send including redirects.
        {" "}Saved on the server for everyone on the project; the global default is in Settings.
      </p>
    </fieldset>
  );
}
