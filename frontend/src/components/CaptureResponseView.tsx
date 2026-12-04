import { Show } from "solid-js";
import type { main } from "../../wailsjs/go/models";
import { formatBytes } from "../historyModel";
import { hasStructure } from "../responseView";
import { NOT_RECORDED } from "../tunnelModel";
import { responseWrap } from "../uiPrefs";
import HistoryKVTable from "./HistoryKVTable";
import ResponseBody from "./ResponseBody";

interface Props {
  response: main.CaptureResponse | null | undefined;
  via: string;
}

const VIA: Record<string, string> = {
  tunnel: "answered live through the tunnel",
  tunnel_fallback: "answered with the fallback response",
  static: "answered with the static response",
};

// What the sender was actually sent (the server's snapshot, every capture):
// status, headers, the body through the standard viewer. Older captures have no
// snapshot.
export default function CaptureResponseView(props: Props) {
  return (
    <Show when={props.response} fallback={<p class="placeholder small">Response sent: {NOT_RECORDED}</p>}>
      {(r) => {
        const like = () => ({ contentType: "", formatted: r().formatted, body: r().body, rawBody: r().raw_body, truncated: r().preview_cut });
        return (
          <div class="capture-response">
            <div class="capture-response-head">
              <strong class="capture-response-status">{r().status}</strong>
              <span class="muted small">{VIA[props.via] ?? ""}</span>
              <span class="muted small">{formatBytes(r().size)}</span>
              <Show when={r().truncated}>
                <span class="history-badge warn" title="The server kept the first 1 MB of what was sent">truncated</span>
              </Show>
            </div>
            <h4>Headers</h4>
            <Show when={r().headers.length > 0} fallback={<p class="muted small">No headers</p>}>
              <HistoryKVTable rows={r().headers.map((h) => ({ key: h.key, value: h.value, off: false }))} />
            </Show>
            <h4>Body</h4>
            <Show when={r().size > 0} fallback={<p class="muted small">No body</p>}>
              <Show when={!r().media} fallback={<p class="muted small">Not a text body ({r().media}).</p>}>
                <Show when={r().preview_cut}><p class="settings-hint">Showing the first 256 KB.</p></Show>
                <div class="history-body capture-response-body">
                  <ResponseBody text={r().body} structured={hasStructure(like())} fallbackNotice={false} wrap={responseWrap()}
                    onFolds={() => undefined} ref={() => undefined} />
                </div>
              </Show>
            </Show>
          </div>
        );
      }}
    </Show>
  );
}
