// Tunnels: the pure display rules (no Solid, no bindings; tunnelModel.test.ts).
// Go owns the behaviour (internal/tunnel: connections, forwarding, ping stats and
// the quality band); this only decides how states, chips and timings LOOK.
// Measured values only: nothing here derives a segment from other numbers.

export type Mode = "static" | "live";

export interface TunnelCfg {
  target_url: string;
  append_path: boolean;
  fallback_on_local_failure: boolean;
  paused: boolean;
}

export interface PingLike {
  current_ms?: number | null;
  min_ms?: number | null;
  avg_ms?: number | null;
  max_ms?: number | null;
  band_avg_ms?: number | null;
  band: string; // good | fair | poor | ""
  unstable: boolean;
  missed: number;
  spark: (number | null)[];
}

export interface StateLike {
  status: string; // connecting | connected | error | stopped
  reason?: string;
  error?: string;
  retry_in_ms?: number;
  ping: PingLike;
}

export const NO_CFG: TunnelCfg = { target_url: "", append_path: true, fallback_on_local_failure: false, paused: false };

// ---- Numbers ----

// "42 ms", "3.4 ms", "1.2 s"; nothing measured → "—".
export function formatMs(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || Number.isNaN(ms)) return "—";
  if (ms >= 10_000) return `${(ms / 1000).toFixed(1)} s`;
  if (ms < 10) return `${ms.toFixed(1)} ms`;
  return `${Math.round(ms)} ms`;
}

// ---- The dot (sidebar row) and the tab's status line ----

export type DotKind = "off" | "paused" | "connecting" | "good" | "fair" | "poor";

export interface Dot {
  kind: DotKind;
  label: string; // short text next to / instead of the dot ("paused", "42 ms" …)
  title: string; // the full explanation (tooltip)
  pulse: boolean;
}

// gray = off / paused (paused says so — distinct from an error), amber pulse =
// connecting or retrying, the quality band's color while connected (the number
// is always in the label: color is never the only signal).
export function tunnelDot(mode: string, cfg: TunnelCfg, state: StateLike | undefined): Dot {
  if (mode !== "live") return { kind: "off", label: "", title: "Static response — no tunnel", pulse: false };
  if (!cfg.target_url) return { kind: "off", label: "no target", title: "Live — set a target URL on this machine to start forwarding", pulse: false };
  if (cfg.paused) return { kind: "paused", label: "paused", title: "Paused on this machine — senders get the fallback response", pulse: false };
  if (!state) return { kind: "connecting", label: "connecting", title: "Connecting…", pulse: true };
  switch (state.status) {
    case "connected": {
      const p = state.ping;
      if (!p.band) return { kind: "connecting", label: "connected", title: "Connected — measuring latency…", pulse: true };
      const avg = formatMs(p.band_avg_ms);
      const title = p.unstable
        ? `Unstable connection — ${p.missed} missed ping${p.missed === 1 ? "" : "s"}`
        : `Connected — ${BAND_TEXT[p.band] ?? p.band}, 30 s average ${avg}`;
      return { kind: p.band as DotKind, label: formatMs(p.current_ms ?? p.band_avg_ms), title, pulse: false };
    }
    case "error":
      return { kind: "connecting", label: "retrying", title: `Reconnecting${state.retry_in_ms ? ` in ${Math.max(1, Math.round(state.retry_in_ms / 1000))} s` : ""} — ${state.error ?? ""}`, pulse: true };
    case "stopped":
      return { kind: "off", label: "stopped", title: state.error ?? "Stopped", pulse: false };
    default:
      return { kind: "connecting", label: "connecting", title: "Connecting…", pulse: true };
  }
}

export const BAND_TEXT: Record<string, string> = { good: "good", fair: "fair", poor: "poor" };

// The tab's one-line status.
export function statusLine(mode: string, cfg: TunnelCfg, state: StateLike | undefined, secure: boolean): string {
  const dot = tunnelDot(mode, cfg, state);
  if (mode !== "live") return "Static response";
  if (!cfg.target_url) return "Not forwarding — set a target URL";
  if (cfg.paused) return "Paused on this machine — senders get the fallback response";
  if (!state) return "Connecting…";
  switch (state.status) {
    case "connected":
      return `Connected (${secure ? "wss" : "ws"}) — forwarding to ${cfg.target_url}`;
    case "error":
      return dot.title;
    case "stopped":
      return `Stopped — ${state.error ?? state.reason ?? ""}`;
    default:
      return "Connecting…";
  }
}

// Switching to Live with no local target: the tab asks for one (no connection until set).
export const needsTargetPrompt = (mode: string, cfg: TunnelCfg) => mode === "live" && cfg.target_url.trim() === "";

// ---- Sparkline ----

// An SVG path of the RTTs (oldest first) in a w×h box; a missed ping breaks the
// line. The y scale starts at 0 and tops at the largest value (min 50 ms, so a
// quiet line does not fill the box).
export function sparkPath(values: (number | null)[], w: number, h: number): string {
  if (values.length === 0) return "";
  const top = Math.max(50, ...values.filter((v): v is number => v !== null));
  const step = values.length > 1 ? w / (values.length - 1) : 0;
  let d = "";
  let pen = false;
  values.forEach((v, i) => {
    if (v === null) {
      pen = false;
      return;
    }
    const x = +(i * step).toFixed(1);
    const y = +(h - (v / top) * h).toFixed(1);
    d += `${pen ? "L" : "M"}${x} ${y} `;
    pen = true;
  });
  return d.trim();
}

// ---- Capture rows ----

export interface SummaryLike {
  responded_via?: string;
  received_at?: string;
  resp_status?: number | null;
  total_ms?: number | null;
  wait_ms?: number | null;
}

export interface Chip {
  kind: "tunnel" | "static" | "fallback" | "pending";
  text: string;
  title: string;
}

// Matches webhookPoll's PENDING_MS (the rows polling re-reads).
const PENDING_WINDOW_MS = 30_000;

export const FALLBACK_TITLE = "Answered with the fallback response — the tunnel was offline, paused or timed out (or the app chose it on a local failure)";

// tunneled → "⇄ 200 · 62 ms · handler 41 ms" (total, the local handler's wait);
// static → "→ 201"; fallback → "⚠ 201". A recent row without a response yet (the
// server stores a capture before answering it) → "… waiting"; older captures
// without a snapshot → none.
export function captureChip(c: SummaryLike, now = Date.now()): Chip | undefined {
  if (c.resp_status === null || c.resp_status === undefined) {
    const recent = !!c.received_at && now - Date.parse(c.received_at) < PENDING_WINDOW_MS;
    return recent && c.responded_via
      ? { kind: "pending", text: "… waiting", title: "Waiting for the response — a live tunnel may take up to 15 s" }
      : undefined;
  }
  const st = c.resp_status;
  switch (c.responded_via) {
    case "tunnel": {
      const parts = [`⇄ ${st}`];
      if (c.total_ms !== null && c.total_ms !== undefined) parts.push(formatMs(c.total_ms));
      if (c.wait_ms !== null && c.wait_ms !== undefined) parts.push(`handler ${formatMs(c.wait_ms)}`);
      return { kind: "tunnel", text: parts.join(" · "), title: "Answered live through the tunnel (total on the server · the local handler's time)" };
    }
    case "static":
      return { kind: "static", text: `→ ${st}`, title: "Answered with the configured static response" };
    case "tunnel_fallback":
      return { kind: "fallback", text: `⚠ ${st}`, title: FALLBACK_TITLE };
  }
  return undefined;
}

// ---- Capture detail: timing table ----

export interface AppTimingsLike {
  app_ms?: number | null;
  connect_ms?: number | null;
  wait_ms?: number | null;
  download_ms?: number | null;
  reused?: boolean;
}

export interface TimingsLike {
  total_ms?: number | null;
  body_read_ms?: number | null;
  tunnel_ms?: number | null;
  respond_ms?: number | null;
  app?: AppTimingsLike | null;
}

export interface TimingRow {
  clock: "server" | "app";
  label: string;
  ms: number | null;
  text: string; // "42 ms", "—" or "reused"
  bar: number; // 0..1 of the largest value ON THE SAME CLOCK (two clocks: never one stacked bar)
  title: string;
}

const SERVER_ROWS: [keyof TimingsLike, string, string][] = [
  ["total_ms", "Total", "Request received → response sent (server)"],
  ["body_read_ms", "Body read", "Reading the request body (server)"],
  ["tunnel_ms", "Tunnel leg", "Frame sent to the app → reply received (server)"],
  ["respond_ms", "Respond", "Writing the response to the sender (server)"],
];
const APP_ROWS: [keyof AppTimingsLike, string, string][] = [
  ["app_ms", "App", "Frame received → reply sent (this app)"],
  ["connect_ms", "Connect", "Connecting to the local server (this app)"],
  ["wait_ms", "Handler (wait)", "Request sent → first response byte: your handler (this app)"],
  ["download_ms", "Download", "First byte → body read (this app)"],
];

const num = (v: unknown): number | null => (typeof v === "number" && !Number.isNaN(v) ? v : null);

// The rows: server-measured always (old captures: all "—"); app-measured only
// for a tunneled capture. Connect reads "reused" when the connection was.
export function timingRows(t: TimingsLike | null | undefined, via: string | undefined): TimingRow[] {
  const server = SERVER_ROWS.map(([k, label, title]) => ({ clock: "server" as const, label, title, ms: num(t?.[k]) }));
  const rows: Omit<TimingRow, "bar" | "text">[] = [...server];
  if (via === "tunnel") {
    for (const [k, label, title] of APP_ROWS) rows.push({ clock: "app", label, title, ms: num(t?.app?.[k]) });
  }
  const max = (clock: string) => Math.max(0, ...rows.filter((r) => r.clock === clock && r.ms !== null).map((r) => r.ms as number));
  return rows.map((r) => {
    const reused = r.clock === "app" && r.label === "Connect" && r.ms === null && !!t?.app?.reused;
    const m = max(r.clock);
    return { ...r, text: reused ? "reused" : formatMs(r.ms), bar: r.ms !== null && m > 0 ? r.ms / m : 0 };
  });
}

// "Response sent" for a capture without a snapshot.
export const NOT_RECORDED = "not recorded (older capture)";
