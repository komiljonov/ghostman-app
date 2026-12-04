// Tunnel state for the sidebar rows and the tunnel tabs: this machine's local
// configs (ListTunnelConfigs) and the live connection states Go pushes
// ("tunnel:state" per change, "tunnel:states" after every sync). Go runs the
// tunnels whether or not any of this is shown.
import { createSignal } from "solid-js";
import { createStore, reconcile } from "solid-js/store";
import {
  ListTunnelConfigs, ReconnectTunnel, ResyncTunnels, SetProjectTunnelsPaused, SetTunnelPaused, SetTunnelTarget, TunnelStates,
} from "../wailsjs/go/main/App";
import type { main, tunnel } from "../wailsjs/go/models";
import { EventsOn } from "../wailsjs/runtime/runtime";
import { handleProblem } from "./authStore";
import { NO_CFG, type TunnelCfg } from "./tunnelModel";

const [configs, setConfigs] = createStore<Record<string, main.TunnelConfig>>({});
const [states, setStates] = createStore<Record<string, tunnel.State>>({});
const [loaded, setLoaded] = createSignal(false);

export const tunnelConfig = (id: string): TunnelCfg => configs[id] ?? NO_CFG;
export const tunnelState = (id: string): tunnel.State | undefined => states[id];
export const tunnelsLoaded = loaded;

let listening = false;
function listen() {
  if (listening || typeof window === "undefined") return;
  listening = true;
  EventsOn("tunnel:state", (s: tunnel.State) => setStates(s.endpoint_id, reconcile(s)));
  EventsOn("tunnel:states", (all: tunnel.State[]) =>
    setStates(reconcile(Object.fromEntries((all ?? []).map((s) => [s.endpoint_id, s])))));
}

// Loads the local configs and the current states (startup, after a list re-fetch).
export async function loadTunnels(): Promise<void> {
  listen();
  const [c, s] = await Promise.all([ListTunnelConfigs(), TunnelStates()]);
  handleProblem(c.error);
  setConfigs(reconcile(c.data ?? {}));
  setStates(reconcile(Object.fromEntries((s ?? []).map((x) => [x.endpoint_id, x]))));
  setLoaded(true);
}

// A tunnel list re-fetch: a teammate may have switched a mode — Go re-checks.
export function tunnelsListChanged() {
  void ResyncTunnels();
  void loadTunnels();
}

async function reloadConfigs() {
  const c = await ListTunnelConfigs();
  handleProblem(c.error);
  if (c.data) setConfigs(reconcile(c.data));
}

export async function saveTunnelTarget(id: string, cfg: Pick<TunnelCfg, "target_url" | "append_path" | "fallback_on_local_failure">) {
  const r = await SetTunnelTarget(id, cfg.target_url, cfg.append_path, cfg.fallback_on_local_failure);
  handleProblem(r.error);
  await reloadConfigs();
  return r.error?.message;
}

export async function setTunnelPaused(id: string, paused: boolean) {
  const r = await SetTunnelPaused(id, paused);
  handleProblem(r.error);
  await reloadConfigs();
  return r.error?.message;
}

export async function setProjectPaused(projectId: string, paused: boolean) {
  const r = await SetProjectTunnelsPaused(projectId, paused);
  handleProblem(r.error);
  await reloadConfigs();
  return r.error?.message;
}

export const reconnectTunnel = (id: string) => void ReconnectTunnel(id);

export function resetTunnels() {
  setConfigs(reconcile({}));
  setStates(reconcile({}));
  setLoaded(false);
}
