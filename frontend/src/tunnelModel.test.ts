import { describe, expect, it } from "vitest";
import {
  captureChip, formatMs, needsTargetPrompt, NO_CFG, sparkPath, statusLine, timingRows, tunnelDot, type PingLike, type StateLike,
} from "./tunnelModel";

const ping = (p: Partial<PingLike> = {}): PingLike => ({ band: "", unstable: false, missed: 0, spark: [], ...p });
const live = { ...NO_CFG, target_url: "http://localhost:8787" };
const connected = (p: Partial<PingLike>): StateLike => ({ status: "connected", ping: ping(p) });

describe("tunnel dot + status", () => {
  it("static / no target / paused are gray; paused says so (not an error)", () => {
    expect(tunnelDot("static", live, undefined)).toMatchObject({ kind: "off" });
    expect(tunnelDot("live", NO_CFG, undefined)).toMatchObject({ kind: "off", label: "no target" });
    expect(tunnelDot("live", { ...live, paused: true }, connected({ band: "good" }))).toMatchObject({ kind: "paused", label: "paused" });
  });
  it("connecting and retrying pulse amber; connected takes the band color, the number always shown", () => {
    expect(tunnelDot("live", live, { status: "connecting", ping: ping() })).toMatchObject({ kind: "connecting", pulse: true });
    expect(tunnelDot("live", live, { status: "error", error: "refused", retry_in_ms: 4000, ping: ping() }))
      .toMatchObject({ kind: "connecting", label: "retrying", title: "Reconnecting in 4 s — refused" });
    expect(tunnelDot("live", live, connected({ band: "good", current_ms: 42, band_avg_ms: 40 })))
      .toMatchObject({ kind: "good", label: "42 ms", title: "Connected — good, 30 s average 40 ms" });
    expect(tunnelDot("live", live, connected({ band: "poor", unstable: true, missed: 2 })))
      .toMatchObject({ kind: "poor", title: "Unstable connection — 2 missed pings" });
    expect(tunnelDot("live", live, { status: "stopped", reason: "replaced", error: "another Ghostman app connected this tunnel", ping: ping() }))
      .toMatchObject({ kind: "off", label: "stopped" });
  });
  it("status line names the scheme and the target", () => {
    expect(statusLine("live", live, connected({ band: "good" }), true)).toBe("Connected (wss) — forwarding to http://localhost:8787");
    expect(statusLine("live", NO_CFG, undefined, true)).toBe("Not forwarding — set a target URL");
  });
  it("switching to Live without a target prompts for one", () => {
    expect(needsTargetPrompt("live", NO_CFG)).toBe(true);
    expect(needsTargetPrompt("live", live)).toBe(false);
    expect(needsTargetPrompt("static", NO_CFG)).toBe(false);
  });
});

describe("numbers and the sparkline", () => {
  it("formats ms", () => {
    expect(formatMs(undefined)).toBe("—");
    expect(formatMs(3.44)).toBe("3.4 ms");
    expect(formatMs(41.6)).toBe("42 ms");
    expect(formatMs(12345)).toBe("12.3 s");
  });
  it("draws RTTs, breaking at missed pings, scaled to the max (≥ 50 ms)", () => {
    expect(sparkPath([], 100, 20)).toBe("");
    expect(sparkPath([25, 50, null, 100], 90, 20)).toBe("M0 15 L30 10 M90 0");
    expect(sparkPath([10], 100, 20)).toBe("M0 16");
  });
});

describe("capture chips (measured values only)", () => {
  it("tunnel / static / fallback / old", () => {
    expect(captureChip({ responded_via: "tunnel", resp_status: 200, total_ms: 62.2, wait_ms: 41.4 }))
      .toMatchObject({ kind: "tunnel", text: "⇄ 200 · 62 ms · handler 41 ms" });
    expect(captureChip({ responded_via: "tunnel", resp_status: 502, total_ms: 12 })!.text).toBe("⇄ 502 · 12 ms"); // no handler measured
    expect(captureChip({ responded_via: "static", resp_status: 201 })).toMatchObject({ kind: "static", text: "→ 201" });
    expect(captureChip({ responded_via: "tunnel_fallback", resp_status: 201 })!.text).toBe("⚠ 201");
    expect(captureChip({ responded_via: "" })).toBeUndefined();
    // Stored, not answered yet (recent): waiting; an old row without a snapshot: nothing.
    const now = Date.parse("2026-12-04T12:00:10Z");
    expect(captureChip({ responded_via: "static", resp_status: null, received_at: "2026-12-04T12:00:05Z" }, now))
      .toMatchObject({ kind: "pending", text: "… waiting" });
    expect(captureChip({ responded_via: "static", resp_status: null, received_at: "2026-12-04T11:00:00Z" }, now)).toBeUndefined();
  });
});

describe("capture timing table", () => {
  const t = { total_ms: 80, body_read_ms: 0.4, tunnel_ms: 60, respond_ms: 1,
    app: { app_ms: 50, connect_ms: null, wait_ms: 40, download_ms: 0.2, reused: true } };
  it("tunneled: server rows + app rows, bars per clock, connect 'reused'", () => {
    const rows = timingRows(t, "tunnel");
    expect(rows.map((r) => `${r.clock}:${r.label}=${r.text}`)).toEqual([
      "server:Total=80 ms", "server:Body read=0.4 ms", "server:Tunnel leg=60 ms", "server:Respond=1.0 ms",
      "app:App=50 ms", "app:Connect=reused", "app:Handler (wait)=40 ms", "app:Download=0.2 ms",
    ]);
    expect(rows[0].bar).toBe(1); // the server clock's max
    expect(rows[4].bar).toBe(1); // the app clock's own max — two clocks, two scales
    expect(rows[6].bar).toBe(0.8);
  });
  it("static: server rows only; old captures: every value '—'", () => {
    expect(timingRows({ total_ms: 3, body_read_ms: 0.1, tunnel_ms: null, respond_ms: 0.2 }, "static").map((r) => r.text))
      .toEqual(["3.0 ms", "0.1 ms", "—", "0.2 ms"]);
    expect(timingRows(undefined, "").every((r) => r.text === "—" && r.clock === "server")).toBe(true);
    // A fallback has no app measurements to show.
    expect(timingRows({ total_ms: 15000 }, "tunnel_fallback").some((r) => r.clock === "app")).toBe(false);
  });
});
