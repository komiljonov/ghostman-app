import { createSignal, For, Match, onCleanup, onMount, Show, Switch } from "solid-js";
import { unresolvedBanner } from "../dynamicVars";
import {
  CopyFilteredResult, CompleteResponseFilter, EvalResponseFilter, SaveFilteredResponseToFile, SaveResponseToFile, WarmResponseFilter,
} from "../../wailsjs/go/main/App";
import { filterAvailability, filterDisplay, saveChoices } from "../responseFilter";
import ResponseFilterBar from "./ResponseFilterBar";
import { ClipboardSetText } from "../../wailsjs/runtime/runtime";
import { main } from "../../wailsjs/go/models";
import { handleProblem } from "../authStore";
import { responseFindTarget } from "../responseSearch";
import {
  allHeadersText, BODY_VIEWS, bodyText, effectiveView, hasStructure, headerLine, prettyFallback, previewFrameAttrs,
  responseMenuKind, toolbarControls, viewAvailability,
} from "../responseView";
import { shownResponseSection } from "../viewChoice";
import { TabState } from "../tabsController";
import { isEditableTarget } from "../treeNav";
import { responseDecode, responseWrap, setResponseWrap } from "../uiPrefs";
import { decodeAvailability, shownBody } from "../jsonEscapes";
import DecodeToggle from "./DecodeToggle";
import ContextMenu, { MenuEntry } from "./ContextMenu";
import Icon from "./Icon";
import ResponseBody, { ResponseBodyApi } from "./ResponseBody";
import Dropdown from "./Dropdown";
import StatusBadge from "./StatusBadge";
import TimingPanel from "./TimingPanel";
import MediaPreview from "./MediaPreview";
import { triggerLabel } from "../timingModel";
import { CONSOLE_EMPTY, consoleBadge } from "../consoleView";
import ConsoleView from "./ConsoleView";
import SaveExampleDialog from "./SaveExampleDialog";

interface Props {
  tab: TabState;
  onView: (fn: (t: TabState) => void) => void;
  onFilterQuery: (query: string) => void; // the request's response_filter (autosaved)
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

// The response half of a tab. Per tab, in memory only.
//
// The toolbar is ONE row with a fixed layout that never changes shape: Body |
// Headers on the left; on the right the Pretty | Raw | Preview switcher, Wrap,
// then status · duration · size in fixed-width slots. Controls that do not apply
// (no response yet, Headers mode, Preview, a non-HTML response) are disabled
// with a tooltip — never hidden — so nothing moves (rules in responseView.ts).
export default function ResponseView(props: Props) {
  // The response the toolbar describes: none while sending or after a failure.
  const shown = () => (props.tab.sending || props.tab.responseError ? undefined : props.tab.response);
  const consoleInfo = () => consoleBadge(props.tab.console);
  // The chosen Body | Headers | Console, or Body while the last send has no script
  // output (the choice is kept: viewChoice.ts).
  const shownSection = () => shownResponseSection(props.tab.responseSection, consoleInfo().count);
  const view = () => {
    const r = shown();
    return r ? effectiveView(r, props.tab.responseView) : props.tab.responseView;
  };
  // The jq filter's result replaces the body in Pretty / Raw while it is on.
  const filtered = () => filterDisplay(props.tab.filter);
  const structured = () => {
    const r = shown();
    const f = filtered();
    if (f.mode === "result") return f.structured;
    return !!r && hasStructure(r);
  };
  const controls = () => toolbarControls({
    hasResponse: !!shown(), section: shownSection(), view: view(), structured: structured(),
  });
  const views = () => viewAvailability(shown());

  let section!: HTMLElement;
  let body: ResponseBodyApi | undefined;
  const [pointerIn, setPointerIn] = createSignal(false);
  const [headerMenu, setHeaderMenu] = createSignal<{ x: number; y: number; row?: number }>();
  const [toast, setToast] = createSignal<{ ok: boolean; text: string }>();
  let toastTimer: ReturnType<typeof setTimeout> | undefined;
  const showToast = (ok: boolean, text: string) => {
    clearTimeout(toastTimer);
    setToast({ ok, text });
    toastTimer = setTimeout(() => setToast(undefined), 8000);
  };

  // Ctrl/Cmd+F: see the focus rule in responseSearch.ts (responseFindTarget). The
  // request body editor and the viewer itself handle the key first (CodeMirror
  // keymaps), so their events arrive here already defaultPrevented.
  const onKey = (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.altKey || e.shiftKey || !(e.ctrlKey || e.metaKey) || e.key.toLowerCase() !== "f") return;
    const active = document.activeElement as HTMLElement | null;
    const focusInResponse = !!active && section.contains(active);
    const target = responseFindTarget({
      focusInResponse,
      pointerInResponse: pointerIn(),
      focusInOtherEditable: !focusInResponse && isEditableTarget(active),
    });
    if (!target || document.querySelector(".modal-backdrop")) return;
    e.preventDefault();
    if (controls().search.enabled) body?.openSearch();
  };
  onMount(() => window.addEventListener("keydown", onKey));
  onCleanup(() => {
    window.removeEventListener("keydown", onKey);
    clearTimeout(toastTimer);
  });

  const [saveMenu, setSaveMenu] = createSignal<{ x: number; y: number }>();
  const [savingExample, setSavingExample] = createSignal(false);
  const report = (result: Awaited<ReturnType<typeof SaveResponseToFile>>, what: string) => {
    handleProblem(result.error);
    if (result.error) return showToast(false, result.error.message);
    const d = result.data;
    if (!d) return; // dialog cancelled
    showToast(true, `Saved ${what} (${d.bytes_written.toLocaleString("en-US")} bytes) to ${d.path}`);
  };
  const saveFiltered = async () => report(await SaveFilteredResponseToFile(props.tab.id, props.tab.draft.response_filter), "the filtered result");
  // With a filter result showing, the save button offers Full body | Filtered result.
  const onSaveClick = (e: MouseEvent) => {
    if (!saveChoices(props.tab.filter)) return void save();
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    setSaveMenu({ x: r.left, y: r.bottom + 2 });
  };
  const copyFiltered = async () => {
    const r = await CopyFilteredResult(props.tab.id, props.tab.draft.response_filter);
    handleProblem(r.error);
    showToast(!r.error, r.error ? r.error.message : "Copied the filtered result");
  };

  const save = async () => {
    const result = await SaveResponseToFile(props.tab.id);
    handleProblem(result.error);
    if (result.error) return showToast(false, result.error.message);
    const d = result.data;
    if (!d) return; // dialog cancelled
    const bytes = `${d.bytes_written.toLocaleString("en-US")} bytes`;
    showToast(true, d.truncated_at_cap
      ? `Saved the first 20 MB (${bytes}) to ${d.path} — the response was larger than the 20 MB cap.`
      : `Saved ${bytes} to ${d.path}`);
  };

  const headerItems = (row?: number): MenuEntry[] => {
    const headers = shown()?.headers ?? [];
    const h = row === undefined ? undefined : headers[row];
    return [
      { label: "Copy value", disabled: !h, onSelect: () => h && void ClipboardSetText(h.value) },
      { label: 'Copy "Key: value"', disabled: !h, onSelect: () => h && void ClipboardSetText(headerLine(h)) },
      "separator",
      { label: "Copy All headers", onSelect: () => void ClipboardSetText(allHeadersText(headers)) },
    ];
  };

  return (
    <section class="response-view" aria-label="Response" ref={section}
      onPointerEnter={() => setPointerIn(true)} onPointerLeave={() => setPointerIn(false)}>
      <div class="response-toolbar">
        <div class="segmented small" role="tablist" aria-label="Response part" title={controls().sections.title}>
          <button type="button" role="tab" disabled={!controls().sections.enabled}
            aria-selected={shownSection() === "body"}
            classList={{ active: shownSection() === "body" }}
            onClick={() => props.onView((t) => (t.responseSection = "body"))}>Body</button>
          <button type="button" role="tab" disabled={!controls().sections.enabled}
            aria-selected={shownSection() === "headers"}
            classList={{ active: shownSection() === "headers" }}
            onClick={() => props.onView((t) => (t.responseSection = "headers"))}>
            Headers <span class="muted resp-count">{shown()?.headers.length ?? ""}</span>
          </button>
          {/* Enabled whenever a send produced script output — also when a pre-script aborted it. */}
          <button type="button" role="tab" disabled={consoleInfo().count === 0}
            title={consoleInfo().count === 0 ? CONSOLE_EMPTY : "Script output of the last send"}
            aria-selected={shownSection() === "console"}
            classList={{ active: shownSection() === "console" }}
            onClick={() => props.onView((t) => (t.responseSection = "console"))}>
            Console
            <span classList={{ "console-badge": true, error: consoleInfo().error, empty: consoleInfo().count === 0 }}
              aria-label={`${consoleInfo().count} console entries${consoleInfo().error ? ", with errors" : ""}`}>
              {consoleInfo().count}
            </span>
          </button>
        </div>
        <span class="row-spacer" />
        <span class="toolbar-slot" title={controls().views.title}>
          <div class="segmented small" role="radiogroup" aria-label="Body view">
            <For each={BODY_VIEWS}>
              {(v) => (
                <button type="button" role="radio" aria-checked={view() === v.id}
                  classList={{ active: !!shown() && view() === v.id }}
                  title={controls().views.enabled ? views()[v.id].title : undefined}
                  disabled={!controls().views.enabled || !views()[v.id].enabled}
                  onClick={() => props.onView((t) => (t.responseView = v.id))}>{v.label}</button>
              )}
            </For>
          </div>
        </span>
        <label classList={{ "choice small toolbar-slot": true, disabled: !controls().wrap.enabled }} title={controls().wrap.title}>
          <input type="checkbox" checked={responseWrap()} disabled={!controls().wrap.enabled}
            onChange={(e) => setResponseWrap(e.currentTarget.checked)} />
          Wrap
        </label>
        <DecodeToggle slot available={controls().wrap.enabled ? decodeAvailability(view() === "pretty") : controls().wrap} />
        <div class="toolbar-icons" role="group" aria-label="Response actions">
          <span class="toolbar-slot" title={controls().search.title}>
            <button type="button" class="toolbar-icon" aria-label="Search in response" disabled={!controls().search.enabled}
              onClick={() => body?.openSearch()}><Icon name="search" /></button>
          </span>
          <span class="toolbar-slot" title={controls().fold.enabled ? "Collapse all (to depth 1)" : controls().fold.title}>
            <button type="button" class="toolbar-icon" aria-label="Collapse all" disabled={!controls().fold.enabled}
              onClick={() => body?.collapseAll()}><Icon name="collapse" /></button>
          </span>
          <span class="toolbar-slot" title={controls().fold.enabled ? "Expand all" : controls().fold.title}>
            <button type="button" class="toolbar-icon" aria-label="Expand all" disabled={!controls().fold.enabled}
              onClick={() => body?.expandAll()}><Icon name="expand" /></button>
          </span>
          <span class="toolbar-slot" title={controls().save.title}>
            <button type="button" class="toolbar-icon" aria-label="Save response to file" disabled={!controls().save.enabled}
              aria-haspopup={saveChoices(props.tab.filter) ? "menu" : undefined}
              onClick={onSaveClick}><Icon name="download" /></button>
          </span>
          <span class="toolbar-slot" title={shown() ? "Save as example (shared with your team)" : "Send the request to save its response as an example"}>
            <button type="button" class="toolbar-icon" aria-label="Save as example" disabled={!shown()}
              aria-haspopup="dialog" onClick={() => setSavingExample(true)}><Icon name="bookmark" /></button>
          </span>
        </div>
        {/* One fixed-size cluster: in a narrow pane it wraps to a second row as a unit
            (depends on the pane width only, never on the mode or the response). */}
        <div class="resp-indicators">
          <span class="toolbar-divider" aria-hidden="true" />
          <span class="resp-status">
            <Show when={shown()} fallback={<span class="muted">—</span>}>
              {(r) => <StatusBadge status={r().status} text={r().statusText} />}
            </Show>
          </span>
          {/* The duration opens the per-hop timing (also after a failed send). */}
          <span class="resp-metric" title={props.tab.hops.length ? "Timing details" : "Duration"}>
            <Dropdown triggerLabel="Timing details" align="right" menuClass="timing-popover" menuRole="dialog"
              disabled={props.tab.hops.length === 0} triggerClass="timing-trigger"
              trigger={<span>{triggerLabel(props.tab.hops, shown()?.durationMs)}<span class="timing-caret" aria-hidden="true">▾</span></span>}>
              {() => <TimingPanel hops={props.tab.hops} />}
            </Dropdown>
          </span>
          <span class="resp-metric" title="Body size">{shown() ? formatBytes(shown()!.bodySize) : ""}</span>
        </div>
      </div>

      <ResponseFilterBar query={props.tab.draft.response_filter} onQuery={(q) => props.onFilterQuery(q)}
        state={props.tab.filter} onState={(s) => props.onView((t) => (t.filter = s))}
        evaluate={(q) => EvalResponseFilter(props.tab.id, q)} complete={(q, all) => CompleteResponseFilter(props.tab.id, q, all)}
        availability={filterAvailability(shown())} onCopy={() => void copyFiltered()}
        onWarm={() => void WarmResponseFilter(props.tab.id)} />
      <div class="response-content">
        <Show when={!props.tab.sending && props.tab.proxyWarning}>
          <p class="notice unresolved-banner" role="status">
            {props.tab.proxyWarning} <span class="muted">(set it in the proxy’s tab — it stays on this machine)</span>
          </p>
        </Show>
        <Show when={!props.tab.sending && props.tab.unresolved.length > 0}>
          <p class="notice unresolved-banner" role="status">
            {unresolvedBanner(props.tab.unresolved)} <span class="muted">(sent literally)</span>
          </p>
        </Show>
        <Switch fallback={<p class="placeholder response-empty">Send the request to see the response.</p>}>
          <Match when={props.tab.sending}>
            <p class="placeholder response-empty">Sending…</p>
          </Match>
          <Match when={shownSection() === "console" && consoleInfo().count > 0}>
            <ConsoleView console={props.tab.console} />
          </Match>
          <Match when={props.tab.responseError}>
            <div class="error response-error" role="alert">
              <strong>Request failed</strong>
              <span>{props.tab.responseError}</span>
            </div>
          </Match>
          <Match when={shown()}>
            {(resp) => (
              <>
                <Show when={resp().truncated}>
                  <p class="notice">Body truncated: showing the first 256 KB of {formatBytes(resp().bodySize)}.</p>
                </Show>
                <Switch>
                  <Match when={shownSection() === "headers"}>
                    <div class="response-headers" onContextMenu={(e) => {
                      if (responseMenuKind({ hasResponse: true, section: "headers", view: view() }) !== "headers") return;
                      e.preventDefault();
                      const tr = (e.target as HTMLElement).closest<HTMLTableRowElement>("tr[data-row]");
                      setHeaderMenu({ x: e.clientX, y: e.clientY, row: tr ? Number(tr.dataset.row) : undefined });
                    }}>
                      <table class="table">
                        <tbody>
                          <For each={resp().headers}>
                            {(h, i) => <tr data-row={i()}><td class="header-key">{h.key}</td><td class="header-value">{h.value}</td></tr>}
                          </For>
                        </tbody>
                      </table>
                    </div>
                  </Match>
                  <Match when={view() === "preview" && resp().media}>
                    <div class="response-media">
                      <MediaPreview media={resp().media} url={resp().mediaUrl ?? ""} contentType={resp().contentType}
                        bytes={resp().bodySize} onSave={() => void save()} />
                    </div>
                  </Match>
                  <Match when={view() === "preview"}>
                    {/* Sandboxed: see previewFrameAttrs (empty sandbox = no scripts, opaque origin). */}
                    <iframe class="response-preview" {...previewFrameAttrs(resp().body)} />
                  </Match>
                  <Match when={filtered().mode === "empty"}>
                    <p class="placeholder response-empty">No matches for this filter.</p>
                  </Match>
                  <Match when={filtered().mode === "result" ? filtered() : undefined}>
                    {(f) => (
                      <ResponseBody text={(f() as { text: string }).text} structured={structured()}
                        fallbackNotice={false} wrap={responseWrap()} onFolds={() => undefined}
                        search={props.tab.responseSearch}
                        onSearch={(s) => props.onView((t) => (t.responseSearch = s))}
                        ref={(api) => (body = api)} />
                    )}
                  </Match>
                  <Match when={true}>
                    <ResponseBody text={shownBody(bodyText(resp(), view()), view() === "pretty", responseDecode())}
                      structured={view() === "pretty" && hasStructure(resp())}
                      fallbackNotice={view() === "pretty" && prettyFallback(resp())}
                      wrap={responseWrap()}
                      folds={view() === "pretty" ? props.tab.responseFolds : undefined}
                      onFolds={(f) => view() === "pretty" && props.onView((t) => (t.responseFolds = f))}
                      search={props.tab.responseSearch}
                      onSearch={(s) => props.onView((t) => (t.responseSearch = s))}
                      ref={(api) => (body = api)} />
                  </Match>
                </Switch>
              </>
            )}
          </Match>
        </Switch>
      </div>
      <Show when={saveMenu()}>
        {(m) => (
          <ContextMenu x={m().x} y={m().y} label="Save response" onClose={() => setSaveMenu(undefined)}
            items={(saveChoices(props.tab.filter) ?? []).map((c) => ({
              label: c.label, disabled: !c.enabled,
              onSelect: () => void (c.id === "full" ? save() : saveFiltered()),
            }))} />
        )}
      </Show>
      <Show when={savingExample()}>
        <SaveExampleDialog source={main.ExampleSource.createFrom({ kind: "response", tab_id: props.tab.id, history_id: 0 })}
          onSaved={(name) => showToast(true, `Saved example “${name}” — see the Examples tab`)}
          onClose={() => setSavingExample(false)} />
      </Show>
      <Show when={headerMenu()}>
        {(m) => <ContextMenu x={m().x} y={m().y} label="Response headers" items={headerItems(m().row)} onClose={() => setHeaderMenu(undefined)} />}
      </Show>
      <Show when={toast()}>
        {(t) => (
          <div classList={{ "response-toast": true, error: !t().ok }} role="status">
            <span>{t().text}</span>
            <button type="button" class="response-toast-close" aria-label="Dismiss" onClick={() => setToast(undefined)}>
              <Icon name="close" size={14} />
            </button>
          </div>
        )}
      </Show>
    </section>
  );
}
