// Pure tab logic (typed tabs, persistence format, reordering, shortcut rules).
// No Solid, no bindings — unit-tested in tabModel.test.ts.

export type TabKind = "request" | "env" | "env_list" | "history" | "webhook" | "proxy" | "changelog";

export interface TabRef {
  kind: TabKind;
  id: string; // request / environment / webhook / proxy id; "" for env_list, history and changelog
}

export const ENV_LIST: TabRef = { kind: "env_list", id: "" };
export const HISTORY: TabRef = { kind: "history", id: "" };
// The release notes (every published version, from the update server).
export const CHANGELOG: TabRef = { kind: "changelog", id: "" };

export const tabKey = (ref: TabRef) => `${ref.kind}:${ref.id}`;

// The ref a tab key names (layouts store keys); undefined for anything unknown.
export function refFromKey(key: string): TabRef | undefined {
  const i = key.indexOf(":");
  if (i < 0) return undefined;
  return toRef({ kind: key.slice(0, i), id: key.slice(i + 1) });
}

export const isTabKey = (key: string) => {
  const ref = refFromKey(key);
  return !!ref && tabKey(ref) === key;
};
export const sameTab = (a: TabRef | undefined, b: TabRef | undefined) => !!a && !!b && a.kind === b.kind && a.id === b.id;

export interface SavedTabs {
  open: TabRef[];
  active?: TabRef;
}

function toRef(v: unknown): TabRef | undefined {
  // The pre-typed format stored bare request ids.
  if (typeof v === "string") return v ? { kind: "request", id: v } : undefined;
  if (!v || typeof v !== "object") return undefined;
  const { kind, id } = v as { kind?: unknown; id?: unknown };
  const sid = typeof id === "string" ? id : "";
  if (kind === "request" || kind === "env" || kind === "webhook" || kind === "proxy") return sid ? { kind, id: sid } : undefined;
  if (kind === "env_list") return ENV_LIST;
  if (kind === "history") return HISTORY;
  if (kind === "changelog") return CHANGELOG;
  // "proxy_list" is retired (proxies live in the sidebar): like any unknown kind it is dropped.
  return undefined;
}

// Accepts both the typed format and the old {open: ["id"], active: "id"}; drops
// unknown entries and duplicates, and an active tab that is not open.
export function normalizeSaved(raw: unknown): SavedTabs {
  const obj = (raw && typeof raw === "object" ? raw : {}) as { open?: unknown; active?: unknown };
  const open: TabRef[] = [];
  const seen = new Set<string>();
  for (const entry of Array.isArray(obj.open) ? obj.open : []) {
    const ref = toRef(entry);
    if (ref && !seen.has(tabKey(ref))) {
      seen.add(tabKey(ref));
      open.push(ref);
    }
  }
  const active = toRef(obj.active);
  return { open, active: active && seen.has(tabKey(active)) ? active : undefined };
}

// Moves the item at `from` so that it lands at insertion slot `drop`, where slots
// are counted between the ORIGINAL positions (0 = before the first tab,
// length = after the last). Returns the same array when nothing moves.
export function reorder<T>(list: T[], from: number, drop: number): T[] {
  if (from < 0 || from >= list.length) return list;
  const slot = Math.max(0, Math.min(drop, list.length));
  if (slot === from || slot === from + 1) return list; // dropped onto itself
  const out = [...list];
  const [item] = out.splice(from, 1);
  out.splice(slot > from ? slot - 1 : slot, 0, item);
  return out;
}

// The insertion slot for a pointer at x, given each tab's left/right edges in order.
export function dropSlot(x: number, rects: { left: number; right: number }[]): number {
  for (let i = 0; i < rects.length; i++) {
    if (x < (rects[i].left + rects[i].right) / 2) return i;
  }
  return rects.length;
}

// Ctrl/Cmd+Enter sends only for an idle request tab with no modal open.
export function canSendShortcut(s: { activeKind?: TabKind; modalOpen: boolean; sending: boolean }): boolean {
  return s.activeKind === "request" && !s.modalOpen && !s.sending;
}

export const isSendShortcut = (e: { key: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean; shiftKey: boolean }) =>
  e.key === "Enter" && (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey;

// What to do with environment tabs after the project's environment list changes:
// relabel renamed ones, close deleted ones.
export const syncEnvTabs = (tabs: { ref: TabRef; name: string }[], envs: { id: string; name: string }[]) =>
  syncNamedTabs("env", tabs, envs);

// The same for any tab kind backed by a server list (environments, webhooks).
export function syncNamedTabs(
  kind: TabKind,
  tabs: { ref: TabRef; name: string }[],
  items: { id: string; name: string }[],
): { rename: { ref: TabRef; name: string }[]; close: TabRef[] } {
  const byId = new Map(items.map((e) => [e.id, e.name]));
  const rename: { ref: TabRef; name: string }[] = [];
  const close: TabRef[] = [];
  for (const t of tabs) {
    if (t.ref.kind !== kind) continue;
    const name = byId.get(t.ref.id);
    if (name === undefined) close.push(t.ref);
    else if (name !== t.name) rename.push({ ref: t.ref, name });
  }
  return { rename, close };
}

// ---- Tab context menu: Close / Close Others / Close All ----

export type CloseMode = "close" | "others" | "all";

export function tabsToClose(keys: string[], target: string, mode: CloseMode): string[] {
  switch (mode) {
    case "close":
      return keys.includes(target) ? [target] : [];
    case "others":
      return keys.filter((k) => k !== target);
    case "all":
      return [...keys];
  }
}

// Closes tabs one after another through the normal close path (each flushes its
// own pending edits); resolves when all are closed.
export async function closeEach(keys: string[], close: (key: string) => Promise<void>): Promise<void> {
  for (const k of keys) await close(k);
}

// ---- Keyboard: Ctrl+Tab / Ctrl+Shift+Tab / Ctrl+W ----

// The next/previous tab in bar order, wrapping around.
export function cycleKey(keys: string[], active: string | undefined, dir: 1 | -1): string | undefined {
  if (keys.length === 0) return undefined;
  const i = active ? keys.indexOf(active) : -1;
  if (i < 0) return dir === 1 ? keys[0] : keys[keys.length - 1];
  return keys[(i + dir + keys.length) % keys.length];
}

export type ShortcutAction = "send" | "next" | "prev" | "close" | "split"
  | "focus1" | "focus2" | "focus3" | "focus4" | "focus5" | "focus6" | "focus7" | "focus8" | "focus9";

type KeyLike = { key: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean; shiftKey: boolean };

export function shortcutAction(e: KeyLike): ShortcutAction | undefined {
  if (e.altKey) return undefined;
  if (isSendShortcut(e)) return "send";
  if (e.key === "Tab" && e.ctrlKey && !e.metaKey) return e.shiftKey ? "prev" : "next";
  if ((e.key === "w" || e.key === "W") && (e.ctrlKey || e.metaKey) && !e.shiftKey) return "close";
  // Editor groups: Ctrl/Cmd+\ splits the active tab right, Ctrl/Cmd+1..9 focuses group N.
  if (e.key === "\\" && (e.ctrlKey || e.metaKey) && !e.shiftKey) return "split";
  if (/^[1-9]$/.test(e.key) && (e.ctrlKey || e.metaKey) && !e.shiftKey) return `focus${e.key}` as ShortcutAction;
  return undefined;
}

// Tab-bar shortcuts (cycle, close) need at least one tab and no modal.
export function canUseTabShortcut(s: { modalOpen: boolean; tabCount: number }): boolean {
  return !s.modalOpen && s.tabCount > 0;
}
