import { createEffect, createSignal, on, Show } from "solid-js";
import { needsTargetPrompt, statusLine, tunnelDot } from "../tunnelModel";
import { reconnectTunnel, saveTunnelTarget, setTunnelPaused, tunnelConfig, tunnelState } from "../tunnelStore";
import FormError from "./FormError";
import Icon from "./Icon";
import TunnelPing from "./TunnelPing";

interface Props {
  endpointId: string;
  mode: string;
  secure: boolean; // the server URL is https → the tunnel uses wss
}

// The Live tunnel section of a tunnel tab: where captures are forwarded on THIS
// machine (target, append-path, what a local failure answers — all local), the
// connection's state with its last error, pause / resume (local, temporary), and
// the latency panel. Go runs the tunnel; this only edits the local config.
export default function TunnelLivePanel(props: Props) {
  const cfg = () => tunnelConfig(props.endpointId);
  const state = () => tunnelState(props.endpointId);
  const dot = () => tunnelDot(props.mode, cfg(), state());
  const [target, setTarget] = createSignal(cfg().target_url);
  const [error, setError] = createSignal<string>();
  const [busy, setBusy] = createSignal(false);
  // The stored target replaces the draft when it changes elsewhere (a save, a reload).
  createEffect(on(() => cfg().target_url, (t) => setTarget(t)));

  const save = async (patch: Partial<{ target_url: string; append_path: boolean; fallback_on_local_failure: boolean }>) => {
    setBusy(true);
    const next = { target_url: cfg().target_url, append_path: cfg().append_path, fallback_on_local_failure: cfg().fallback_on_local_failure, ...patch };
    setError(await saveTunnelTarget(props.endpointId, next));
    setBusy(false);
  };
  const commitTarget = () => {
    if (target().trim() !== cfg().target_url) void save({ target_url: target().trim() });
  };
  const togglePause = async () => {
    setBusy(true);
    setError(await setTunnelPaused(props.endpointId, !cfg().paused));
    setBusy(false);
  };

  return (
    <section class="tunnel-live" aria-label="Live tunnel">
      <div class="tunnel-status-row">
        <span classList={{ "tunnel-dot": true, [dot().kind]: true, pulse: dot().pulse }} title={dot().title} />
        <span class="tunnel-status" role="status" title={dot().title}>{statusLine(props.mode, cfg(), state(), props.secure)}</span>
        <span class="row-spacer" />
        <Show when={state()?.status === "stopped" && state()?.reason === "replaced"}>
          <button type="button" class="small" onClick={() => reconnectTunnel(props.endpointId)}
            title="Take this tunnel back: the other app's connection is closed">Reconnect</button>
        </Show>
        <button type="button" class="small" disabled={busy() || !cfg().target_url} onClick={() => void togglePause()}
          title={!cfg().target_url ? "Set a target URL first" : cfg().paused ? "Connect again" : "Close the tunnel on this machine; senders get the fallback response"}>
          <Icon name={cfg().paused ? "play" : "pause"} size={14} /> {cfg().paused ? "Resume" : "Pause"}
        </button>
      </div>

      <Show when={needsTargetPrompt(props.mode, cfg())}>
        <p class="tunnel-prompt" role="alert">Set the local URL to forward to — nothing is connected until you do.</p>
      </Show>

      <div class="tunnel-target">
        <label class="tunnel-target-field">
          <span>Target URL</span>
          <input type="text" spellcheck={false} placeholder="http://localhost:8787" aria-label="Target URL" value={target()}
            disabled={busy()} ref={(el) => needsTargetPrompt(props.mode, cfg()) && queueMicrotask(() => el.focus())}
            onInput={(e) => setTarget(e.currentTarget.value)}
            onBlur={commitTarget}
            onKeyDown={(e) => {
              if (e.key === "Enter") commitTarget();
              if (e.key === "Escape") setTarget(cfg().target_url);
            }} />
        </label>
        <label class="choice small">
          <input type="checkbox" checked={cfg().append_path} disabled={busy()}
            onChange={(e) => void save({ append_path: e.currentTarget.checked })} />
          Append the request's path and query to the target
        </label>
        <label class="choice small">
          <input type="checkbox" checked={cfg().fallback_on_local_failure} disabled={busy()}
            onChange={(e) => void save({ fallback_on_local_failure: e.currentTarget.checked })} />
          Answer with the fallback response when the local server fails
          <span class="muted"> (otherwise the sender gets 502 with the reason)</span>
        </label>
        <p class="muted small">Target, path, failure handling and pause are stored on this machine only — each teammate forwards to their own.</p>
        <FormError message={error()} />
      </div>

      <TunnelPing state={state()} />
    </section>
  );
}
