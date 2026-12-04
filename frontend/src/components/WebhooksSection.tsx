import { createEffect, createMemo, createSignal, For, on, onCleanup, Show } from "solid-js";
import { CreateWebhook, DeleteWebhook, SetWebhookOrder, UpdateWebhook } from "../../wailsjs/go/main/App";
import { api, main } from "../../wailsjs/go/models";
import { ClipboardSetText } from "../../wailsjs/runtime/runtime";
import { handleProblem } from "../authStore";
import { createAction } from "../action";
import { effectiveDomain, hookUrls, isNotConfigured, NOT_CONFIGURED_TEXT } from "../webhookModel";
import {
  feedOf, hookDomains, hookMetaLoaded, loadWebhooks, reloadWebhooks, webhooks, webhooksError, webhooksLoaded,
} from "../webhookStore";
import ConfirmDialog from "./ConfirmDialog";
import ContextMenu, { MenuEntry } from "./ContextMenu";
import FormError from "./FormError";
import Icon from "./Icon";
import RowDragLayer from "./RowDragLayer";
import { createRowDrag } from "../rowDrag";
import { saveOrder } from "../rowOrder";
import { tunnelDot } from "../tunnelModel";
import { setProjectPaused, setTunnelPaused, tunnelConfig, tunnelState } from "../tunnelStore";

interface Props {
  projectId: string;
  refreshTick: number;
  onOpen: (id: string, name: string) => void;
  // A webhook tab is open (and therefore polled) for this endpoint.
  isOpen: (id: string) => boolean;
  expanded: boolean; // the section's state lives in SidebarPanels (persisted per project)
  onToggle: () => void;
  onExpand: () => void;
}

// The "Tunnels" section (UI name; the API says webhooks) of the sidebar's bottom area (SidebarPanels): one bar
// (chevron, title, endpoint count, "+") and, expanded, the endpoint list. The
// area's height, the divider and the expanded state belong to SidebarPanels.
export default function WebhooksSection(props: Props) {
  const [creating, setCreating] = createSignal(false);
  const [newName, setNewName] = createSignal("");
  const [notConfigured, setNotConfigured] = createSignal(false);
  const [renamingId, setRenamingId] = createSignal<string>();
  // Rows drag to reorder (rowDrag.ts): the server has no webhook order, so it is
  // LOCAL to this machine (SetWebhookOrder; ListWebhooks applies it), then re-fetched.
  let list: HTMLUListElement | undefined;
  const [orderError, setOrderError] = createSignal<string>();
  const drag = createRowDrag({
    list: () => list,
    ignore: "input, button",
    label: (id) => webhooks().find((x) => x.id === id)?.name ?? "",
    onDrop: (order) => void saveOrder(order, {
      save: async (ids) => {
        const r = await SetWebhookOrder(props.projectId, ids);
        handleProblem(r.error);
        return r;
      },
      reload: reloadWebhooks,
      onError: setOrderError,
    }),
  });
  const [renameDraft, setRenameDraft] = createSignal("");
  const [rowError, setRowError] = createSignal<string>();
  const [deleting, setDeleting] = createSignal<api.Webhook>();
  const [menu, setMenu] = createSignal<{ hook: api.Webhook; x: number; y: number }>();
  const [barMenu, setBarMenu] = createSignal<{ x: number; y: number }>();
  const [copied, setCopied] = createSignal<string>();
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(copiedTimer));

  const off = () => hookMetaLoaded() && hookDomains().length === 0;

  // Per project: load its endpoints.
  const projectId = createMemo(() => props.projectId);
  createEffect(on(projectId, async (id) => {
    setCreating(false);
    setRenamingId(undefined);
    setRowError(undefined);
    setNotConfigured(false);
    await loadWebhooks(id);
  }));
  createEffect(on(() => props.refreshTick, () => void reloadWebhooks(), { defer: true }));

  // ---- Create ----
  const create = createAction((name: string) => CreateWebhook(props.projectId, name));
  const startCreate = () => {
    props.onExpand();
    setCreating(true);
    setNotConfigured(false);
    create.setError(undefined);
  };
  const submitCreate = async (e: SubmitEvent) => {
    e.preventDefault();
    const result = await create.run(newName().trim());
    if (!result) return;
    if (isNotConfigured(result.error)) {
      create.setError(undefined);
      setNotConfigured(true);
      setCreating(false);
      return;
    }
    if (result.data) {
      setNewName("");
      setCreating(false);
      await reloadWebhooks(); // never patched locally
      props.onOpen(result.data.id, result.data.name);
    }
  };

  // ---- Rename / delete / copy ----
  const startRename = (h: api.Webhook) => {
    setRowError(undefined);
    setRenameDraft(h.name);
    setRenamingId(h.id);
  };
  let renamingBusy = false;
  const submitRename = async () => {
    const id = renamingId();
    const h = webhooks().find((x) => x.id === id);
    if (!id || !h || renamingBusy) return;
    const name = renameDraft().trim();
    if (name === "" || name === h.name) return setRenamingId(undefined);
    renamingBusy = true;
    const result = await UpdateWebhook(id, main.WebhookPatchInput.createFrom({ name }));
    renamingBusy = false;
    handleProblem(result.error);
    setRowError(result.error?.message);
    if (!result.error) setRenamingId(undefined);
    await reloadWebhooks(); // open tabs relabel through MainScreen's sync
  };
  const copyURL = (h: api.Webhook) => {
    const d = effectiveDomain(h.domain, hookDomains());
    if (d.off) return;
    void ClipboardSetText(hookUrls(h.slug, d.domain).primary);
    clearTimeout(copiedTimer);
    setCopied(h.id);
    copiedTimer = setTimeout(() => setCopied(undefined), 1500);
  };
  const pause = async (id: string, paused: boolean) => setRowError(await setTunnelPaused(id, paused));
  const menuItems = (h: api.Webhook): MenuEntry[] => [
    { label: "Open", onSelect: () => props.onOpen(h.id, h.name) },
    tunnelConfig(h.id).paused
      ? { label: "Resume tunnel", icon: "play", disabled: h.mode !== "live", onSelect: () => void pause(h.id, false) }
      : { label: "Pause tunnel", icon: "pause", disabled: h.mode !== "live" || !tunnelConfig(h.id).target_url, onSelect: () => void pause(h.id, true) },
    { label: "Rename", icon: "pencil", onSelect: () => startRename(h) },
    { label: "Copy URL", icon: "duplicate", disabled: off(), onSelect: () => copyURL(h) },
    "separator",
    { label: "Delete", icon: "trash", danger: true, onSelect: () => setDeleting(h) },
  ];

  const count = () => webhooks().length;

  return (
    <section classList={{ "panel-section": true, expanded: props.expanded }} aria-label="Tunnels">
      <div class="hooks-bar">
        <button type="button" class="hooks-toggle" aria-expanded={props.expanded} onClick={() => props.onToggle()}
          title={props.expanded ? "Collapse tunnels" : "Show tunnels"}>
          <Icon name="chevron" class={props.expanded ? "hooks-chevron open" : "hooks-chevron"} size={14} />
          <span class="menu-heading">Tunnels</span>
          <span class="hooks-count" aria-label={`${count()} tunnels`}>{count()}</span>
        </button>
        <button type="button" class="row-menu-trigger" aria-label="Tunnels actions" aria-haspopup="menu" disabled={count() === 0}
          onClick={(e) => {
            const r = e.currentTarget.getBoundingClientRect();
            setBarMenu({ x: r.left, y: r.bottom });
          }}>
          <Icon name="dots" />
        </button>
        <button type="button" class="row-menu-trigger add" aria-label="New tunnel"
          disabled={off()} title={off() ? NOT_CONFIGURED_TEXT : "New tunnel"} onClick={startCreate}>
          <Icon name="plus" />
        </button>
      </div>
      <Show when={props.expanded}>
        <div class="hooks-body">
          <Show when={creating() && !off()}>
            <form class="hooks-create" onSubmit={submitCreate}>
              <input type="text" placeholder="Tunnel name, e.g. Payme callbacks" aria-label="Tunnel name" value={newName()}
                disabled={create.pending()} maxLength={100} ref={(el) => queueMicrotask(() => el.focus())}
                onInput={(e) => setNewName(e.currentTarget.value)}
                onKeyDown={(e) => {
                  if (e.key === "Escape") {
                    setCreating(false);
                    create.setError(undefined);
                  }
                }} />
              <div class="row">
                <button class="primary small-button" type="submit" disabled={create.pending() || newName().trim() === ""}>
                  {create.pending() ? "Creating…" : "Create"}
                </button>
                <button type="button" class="small-button" onClick={() => {
                  setCreating(false);
                  create.setError(undefined);
                }}>Cancel</button>
              </div>
              <FormError message={create.error()} />
            </form>
          </Show>
          <Show when={off() || notConfigured()}>
            <p class="hooks-note muted small">{NOT_CONFIGURED_TEXT}</p>
          </Show>
          <FormError message={rowError() || webhooksError()} />
          <Show when={webhooksLoaded()} fallback={<Show when={!webhooksError()}><p class="placeholder small tree-note">Loading…</p></Show>}>
            <Show when={count() > 0} fallback={
              <Show when={!off() && !creating()}>
                <p class="placeholder small tree-note">
                  No tunnels yet — <button type="button" class="link-button" onClick={startCreate}>create one</button>
                </p>
              </Show>
            }>
              <FormError message={orderError()} />
              <ul class="hooks-list" aria-label="Tunnels" ref={list} onPointerDown={drag.onPointerDown}>
                <For each={webhooks()}>
                  {(h) => {
                    // The tunnel's dot: gray off / paused, amber pulse connecting, the
                    // quality band while connected — always with its text (label).
                    const dot = () => tunnelDot(h.mode, tunnelConfig(h.id), tunnelState(h.id));
                    const unseen = () => feedOf(h.id)?.unseen ?? 0;
                    return (
                      <li classList={{ "hooks-row": true, open: props.isOpen(h.id), "drag-source": drag.isDragging(h.id) }}
                        data-drag-id={h.id}
                        onClick={() => !drag.consumeClick() && renamingId() !== h.id && props.onOpen(h.id, h.name)}
                        onContextMenu={(e) => {
                          e.preventDefault();
                          setMenu({ hook: h, x: e.clientX, y: e.clientY });
                        }}>
                        <Icon name="webhook" class="hooks-row-icon" size={14} />
                        <Show when={renamingId() === h.id} fallback={<span class="hooks-row-name" title={h.name}>{h.name}</span>}>
                          <input class="tree-rename" aria-label="New name" value={renameDraft()} maxLength={100}
                            ref={(el) => queueMicrotask(() => {
                              el.focus();
                              el.select();
                            })}
                            onClick={(e) => e.stopPropagation()}
                            onInput={(e) => setRenameDraft(e.currentTarget.value)}
                            onKeyDown={(e) => {
                              if (e.key === "Enter") void submitRename();
                              if (e.key === "Escape") setRenamingId(undefined);
                            }}
                            onBlur={() => void submitRename()} />
                        </Show>
                        <Show when={copied() === h.id}><span class="hooks-copied small">Copied</span></Show>
                        <Show when={unseen() > 0}>
                          <span class="unseen-badge" title={`${unseen()} new captured request${unseen() === 1 ? "" : "s"}`}>{unseen()}</span>
                        </Show>
                        <Show when={dot().label}><span classList={{ "tunnel-label small": true, [dot().kind]: true }} title={dot().title}>{dot().label}</span></Show>
                        <span classList={{ "tunnel-dot": true, [dot().kind]: true, pulse: dot().pulse }} title={dot().title}
                          role="img" aria-label={dot().title} />
                        <button type="button" class="row-menu-trigger" aria-label={`Actions for ${h.name}`} tabIndex={-1}
                          aria-haspopup="menu"
                          onClick={(e) => {
                            e.stopPropagation();
                            const r = e.currentTarget.getBoundingClientRect();
                            setMenu({ hook: h, x: e.detail === 0 ? r.left : e.clientX, y: e.detail === 0 ? r.bottom : e.clientY });
                          }}>
                          <Icon name="dots" />
                        </button>
                      </li>
                    );
                  }}
                </For>
              </ul>
              <RowDragLayer view={drag.view()} />
            </Show>
          </Show>
        </div>
      </Show>
      <Show when={menu()}>
        {(m) => <ContextMenu x={m().x} y={m().y} label="Tunnel actions" items={menuItems(m().hook)} onClose={() => setMenu(undefined)} />}
      </Show>
      <Show when={barMenu()}>
        {(m) => (
          <ContextMenu x={m().x} y={m().y} label="Tunnels actions" onClose={() => setBarMenu(undefined)} items={[
            { label: "Pause all tunnels", icon: "pause", onSelect: () => void setProjectPaused(props.projectId, true).then(setRowError) },
            { label: "Resume all", icon: "play", onSelect: () => void setProjectPaused(props.projectId, false).then(setRowError) },
          ]} />
        )}
      </Show>
      <Show when={deleting()}>
        {(h) => (
          <ConfirmDialog title="Delete tunnel"
            message={`Delete “${h().name}”? Its captured requests are deleted too, and senders get 404 from now on.`}
            confirmLabel="Delete tunnel"
            action={() => DeleteWebhook(h().id)}
            onDone={() => void reloadWebhooks()}
            onClose={() => setDeleting(undefined)} />
        )}
      </Show>
    </section>
  );
}
