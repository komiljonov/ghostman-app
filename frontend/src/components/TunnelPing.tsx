import { Show } from "solid-js";
import type { tunnel } from "../../wailsjs/go/models";
import { BAND_TEXT, formatMs, sparkPath } from "../tunnelModel";

interface Props {
  state: tunnel.State | undefined;
}

const SPARK_W = 160;
const SPARK_H = 28;

// The connected tunnel's latency (app pings every 5 s, RTT on this machine's
// clock, kept in memory): now · min / avg / max over 5 minutes · the band of the
// 30 s average (its color AND its words) · a sparkline. Disconnected → "—".
export default function TunnelPing(props: Props) {
  const p = () => (props.state?.status === "connected" ? props.state.ping : undefined);
  const band = () => p()?.band ?? "";
  return (
    <div class="tunnel-ping" aria-label="Tunnel latency">
      <div class="tunnel-ping-now">
        <span class="muted small">Ping</span>
        <strong classList={{ "tunnel-ping-value": true, [`band-${band()}`]: !!band() }}>{formatMs(p()?.current_ms)}</strong>
      </div>
      <div class="tunnel-ping-stats muted small" title="Over the last 5 minutes">
        min {formatMs(p()?.min_ms)} · avg {formatMs(p()?.avg_ms)} · max {formatMs(p()?.max_ms)}
        <Show when={(p()?.missed ?? 0) > 0}> · {p()!.missed} missed</Show>
      </div>
      <Show when={band()} fallback={<span class="tunnel-band none small">—</span>}>
        <span classList={{ "tunnel-band small": true, [`band-${band()}`]: true }}
          title={p()!.unstable ? "Unstable connection — 2 or more pings in a row went unanswered" : "Quality of the 30-second average: good < 100 ms, fair 100–300 ms, poor > 300 ms"}>
          {p()!.unstable ? "unstable" : BAND_TEXT[band()] ?? band()} · {formatMs(p()!.band_avg_ms)} avg
        </span>
      </Show>
      <svg class="tunnel-spark" width={SPARK_W} height={SPARK_H} viewBox={`0 0 ${SPARK_W} ${SPARK_H}`} aria-hidden="true">
        <path classList={{ [`band-${band()}`]: !!band() }} d={sparkPath(p()?.spark ?? [], SPARK_W, SPARK_H - 2)} />
      </svg>
    </div>
  );
}
