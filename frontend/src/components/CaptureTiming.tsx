import { For, Show } from "solid-js";
import { timingRows, type TimingsLike } from "../tunnelModel";

interface Props {
  timings: TimingsLike | null | undefined;
  via: string;
}

// A capture's measured timings: one row + one simple bar per metric, server-
// measured rows (Total, Body read, Tunnel leg, Respond) and — tunneled only —
// app-measured rows (App, Connect, Handler, Download). Two clocks: each group's
// bars are scaled to its own largest value, never stacked into one bar.
export default function CaptureTiming(props: Props) {
  const rows = () => timingRows(props.timings, props.via);
  const group = (clock: "server" | "app") => rows().filter((r) => r.clock === clock);
  const table = (clock: "server" | "app", title: string) => (
    <section class="capture-timing-group" aria-label={title}>
      <h4>{title}</h4>
      <table class="capture-timing">
        <tbody>
          <For each={group(clock)}>
            {(r) => (
              <tr title={r.title}>
                <th scope="row">{r.label}</th>
                <td class="capture-timing-bar-cell">
                  <span class="capture-timing-bar" style={{ width: `${Math.max(r.bar * 100, r.ms !== null ? 1 : 0)}%` }} />
                </td>
                <td classList={{ "capture-timing-ms": true, muted: r.ms === null }}>{r.text}</td>
              </tr>
            )}
          </For>
        </tbody>
      </table>
    </section>
  );
  return (
    <div class="capture-timings">
      <Show when={!props.timings}>
        <p class="settings-hint">No timings were recorded for this capture (older capture).</p>
      </Show>
      {table("server", "Server (measured on the server)")}
      <Show when={props.via === "tunnel"}>{table("app", "App (measured by this app)")}</Show>
    </div>
  );
}
