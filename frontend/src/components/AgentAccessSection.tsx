import { createEffect, createSignal, on, onMount, Show } from "solid-js";
import { ClipboardSetText } from "../../wailsjs/runtime/runtime";
import { agentAccess, refreshAgentAccess, regenerateAgentToken, setAgentEnabled, setAgentPort } from "../agentStore";
import { claudeCommand, maskedCommand, maskToken, MCP_DEFAULT_PORT, MCP_MAX_PORT, MCP_MIN_PORT, parsePort, statusLine } from "../agentAccess";
import FormError from "./FormError";

interface Props {
  // Scrolled into view when Settings was opened for this section (the top-bar indicator).
  focus?: boolean;
}

// Settings → Agent access (MCP): a local MCP server inside the app so code agents
// can work in the open project (agent_access.go). Everything here is local.
export default function AgentAccessSection(props: Props) {
  let box: HTMLFieldSetElement | undefined;
  const [portText, setPortText] = createSignal(String(MCP_DEFAULT_PORT));
  const [error, setError] = createSignal<string>();
  const [shown, setShown] = createSignal(false);
  const [confirming, setConfirming] = createSignal(false);
  const [copied, setCopied] = createSignal<string>();
  const s = () => agentAccess();
  const port = () => s()?.port ?? MCP_DEFAULT_PORT;
  const token = () => s()?.token ?? "";

  onMount(async () => {
    await refreshAgentAccess();
    if (props.focus) box?.scrollIntoView({ block: "start" });
  });
  // The field follows the stored port (initial load, a refused value).
  createEffect(on(port, (p) => setPortText(String(p))));

  const commitPort = () => {
    const r = parsePort(portText());
    if ("error" in r) {
      setError(`${r.error.charAt(0).toUpperCase()}${r.error.slice(1)} — not saved.`);
      return;
    }
    if (r.port === port()) {
      setError(undefined);
      return;
    }
    void setAgentPort(r.port).then(setError);
  };
  const copy = (what: string, text: string) => {
    void ClipboardSetText(text).then((ok) => {
      setCopied(ok ? what : undefined);
      setTimeout(() => setCopied(undefined), 2000);
    });
  };
  const line = () => (s() ? statusLine(s()!) : undefined);

  return (
    <fieldset class="settings-section agent-access" ref={box}>
      <legend>Agent access (MCP)</legend>
      <label class="choice settings-check">
        <input type="checkbox" checked={s()?.enabled ?? false} disabled={!s()}
          onChange={(e) => void setAgentEnabled(e.currentTarget.checked).then(setError)} />
        Let code agents use Ghostman (a local MCP server)
      </label>
      <label class="field">
        <span>Port</span>
        <input type="number" aria-label="MCP server port" class="settings-number" min={MCP_MIN_PORT} max={MCP_MAX_PORT} step={1}
          value={portText()} onInput={(e) => setPortText(e.currentTarget.value)} onChange={commitPort}
          onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); commitPort(); } }} />
      </label>
      <Show when={line()}>
        {(l) => <p classList={{ "agent-status small": true, [l().tone]: true }} role="status">{l().text}</p>}
      </Show>
      <FormError message={error()} />
      <Show when={token()}>
        <div class="agent-token">
          <span class="agent-token-label">Token</span>
          <code class="agent-token-value">{shown() ? token() : maskToken(token())}</code>
          <button type="button" class="small" onClick={() => setShown((v) => !v)}>{shown() ? "Hide" : "Show"}</button>
          <button type="button" class="small" onClick={() => copy("token", token())}>{copied() === "token" ? "Copied" : "Copy"}</button>
          <Show when={!confirming()} fallback={
            <span class="agent-confirm">
              <span class="small">The old token stops working at once.</span>
              <button type="button" class="small danger" onClick={() => {
                setConfirming(false);
                void regenerateAgentToken().then(setError);
              }}>Regenerate</button>
              <button type="button" class="small" onClick={() => setConfirming(false)}>Cancel</button>
            </span>
          }>
            <button type="button" class="small" onClick={() => setConfirming(true)}>Regenerate…</button>
          </Show>
        </div>
        <div class="agent-command">
          <code class="agent-command-text">{shown() ? claudeCommand(port(), token()) : maskedCommand(port(), token())}</code>
          <button type="button" class="small" onClick={() => copy("command", claudeCommand(port(), token()))}>
            {copied() === "command" ? "Copied" : "Copy command"}
          </button>
        </div>
      </Show>
      <p class="settings-hint">
        Agents can read, edit and delete things in this project and send requests with your local secrets. Responses are
        returned to the agent as is.
      </p>
      <p class="settings-hint">
        Listens on 127.0.0.1 only and needs the token. Add it to Claude Code with the command above (it includes the token).
      </p>
    </fieldset>
  );
}
