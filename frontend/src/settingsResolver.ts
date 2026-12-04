// Cascading settings resolution — the one mechanism for every per-node setting
// (follow_redirects; auth below, without a global level; proxy below, auth-shaped with a global level; timeout below). The server only stores each node's
// value; resolution happens here, purely over the tree store (the folder and
// request lists already carry the fields) plus the global value: no bridge calls.
//
// Values at each level (a request, then its folders bottom-up):
//   explicit (e.g. "on" / "off")  → that value, from that node
//   "global"                      → the global value; the walk STOPS (ancestors ignored)
//   "inherit"                     → ask the next ancestor; past the root → global
import type { AuthConfig } from "./auth";
import type { NodeProxy, NodeSettingKey, NodeTimeout, Tree, TreeNode } from "./tree";

export const INHERIT = "inherit";
export const GLOBAL = "global";

// One level of the chain: the node's own value for the setting.
export interface Level {
  id: string;
  kind: "request" | "folder";
  name: string;
  value: string; // "inherit" | "global" | an explicit value
}

export type Source =
  | { kind: "node"; id: string; nodeKind: "request" | "folder"; name: string }
  | { kind: "global" }
  | { kind: "default" }; // the end of a chain without a global level (auth: no auth)

export interface Resolved<T> {
  value: T;
  source: Source;
}

// node first, then its ancestors from the nearest folder up to the root.
export function resolveSetting<T>(node: Level, ancestorsBottomUp: Level[], globalValue: T, explicit: (v: string) => T | undefined): Resolved<T> {
  for (const level of [node, ...ancestorsBottomUp]) {
    if (level.value === GLOBAL) return { value: globalValue, source: { kind: "global" } };
    if (level.value === INHERIT || level.value === "") continue;
    const v = explicit(level.value);
    if (v === undefined) continue; // unknown value (newer server?): treat as inherit
    return { value: v, source: { kind: "node", id: level.id, nodeKind: level.kind, name: level.name } };
  }
  return { value: globalValue, source: { kind: "global" } };
}

const levelOf = (n: TreeNode, key: NodeSettingKey): Level => ({ id: n.id, kind: n.kind, name: n.name, value: n.settings[key] ?? INHERIT });

// The folders above a node, nearest first.
export function ancestorFolders(tree: Tree, node: TreeNode): TreeNode[] {
  const out: TreeNode[] = [];
  const seen = new Set<string>();
  let parentId = node.kind === "folder" ? node.parentId : node.folderId;
  while (parentId && !seen.has(parentId)) {
    seen.add(parentId);
    const f = tree.folders.get(parentId);
    if (!f) break;
    out.push(f);
    parentId = f.parentId;
  }
  return out;
}

// Resolve a setting for a request or folder by id, from the tree store.
export function resolveInTree<T>(tree: Tree, id: string, key: NodeSettingKey, globalValue: T, explicit: (v: string) => T | undefined): Resolved<T> | undefined {
  const node = tree.requests.get(id) ?? tree.folders.get(id);
  if (!node) return undefined;
  return resolveSetting(levelOf(node, key), ancestorFolders(tree, node).map((f) => levelOf(f, key)), globalValue, explicit);
}

// What a node would get if its own value were "inherit": the chain above it.
export function resolveParent<T>(tree: Tree, id: string, key: NodeSettingKey, globalValue: T, explicit: (v: string) => T | undefined): Resolved<T> | undefined {
  const node = tree.requests.get(id) ?? tree.folders.get(id);
  if (!node) return undefined;
  const self: Level = { ...levelOf(node, key), value: INHERIT };
  return resolveSetting(self, ancestorFolders(tree, node).map((f) => levelOf(f, key)), globalValue, explicit);
}

export function sourceLabel(source: Source): string {
  if (source.kind === "global") return "global";
  if (source.kind === "default") return "nothing set in parents";
  return source.nodeKind === "folder" ? `from folder ‘${source.name}’` : "this request";
}

// ---- Auth: a cascading setting WITHOUT a global level ----
//
// Values at each level (a request, then its folders bottom-up):
//   "bearer" / "basic" / "api_key" → that node's full config; stop
//   "none"                         → explicitly no auth; stop (source = that node)
//   "inherit"                      → ask the next ancestor; past the root → no auth (source = default)
// So "none" and "inherit" differ only below a folder that sets auth.

export interface AuthLevel {
  id: string;
  kind: "request" | "folder";
  name: string;
  auth: AuthConfig;
}

export interface ResolvedAuth {
  config: AuthConfig | null; // null = no auth
  source: Source;
}

const EXPLICIT_AUTH = new Set(["bearer", "basic", "api_key", "jwt"]);

// A type that IS a config (adds credentials) — not inherit / none / unknown.
export const isExplicitAuth = (t: string) => EXPLICIT_AUTH.has(t);

export function resolveAuth(node: AuthLevel, ancestorsBottomUp: AuthLevel[]): ResolvedAuth {
  for (const level of [node, ...ancestorsBottomUp]) {
    const t = level.auth.type;
    const source: Source = { kind: "node", id: level.id, nodeKind: level.kind, name: level.name };
    if (t === "none") return { config: null, source };
    if (EXPLICIT_AUTH.has(t)) return { config: level.auth, source };
    // "inherit", "" and unknown values (newer server?) fall through
  }
  return { config: null, source: { kind: "default" } };
}

const authLevelOf = (n: TreeNode): AuthLevel => ({ id: n.id, kind: n.kind, name: n.name, auth: n.auth });

// A node's effective auth from the tree store; `own` replaces the node's stored
// config (a request tab's unsaved draft). Undefined when the node is not in the tree.
export function resolveAuthInTree(tree: Tree, id: string, own?: AuthConfig): ResolvedAuth | undefined {
  const node = tree.requests.get(id) ?? tree.folders.get(id);
  if (!node) return undefined;
  const self = authLevelOf(node);
  return resolveAuth(own ? { ...self, auth: own } : self, ancestorFolders(tree, node).map(authLevelOf));
}

// What a node would get with "inherit": the chain above it.
export function resolveAuthParent(tree: Tree, id: string): ResolvedAuth | undefined {
  const node = tree.requests.get(id) ?? tree.folders.get(id);
  if (!node) return undefined;
  const self = authLevelOf(node);
  return resolveAuth({ ...self, auth: { ...self.auth, type: INHERIT } }, ancestorFolders(tree, node).map(authLevelOf));
}

// ---- Proxy: auth-shaped, WITH a global level (per project, local) ----
//
// Values at each level (a request, then its folders bottom-up):
//   "proxy" + a proxy of the project → that proxy; stop
//   "proxy" + a deleted / unknown id  → treated as "inherit"
//   "none"                            → direct; stop (source = that node)
//   "global"                          → the global default; stop
//   "inherit"                         → ask the next ancestor; past the root → the global default
// The global default is "none" (direct) or a proxy id; an id no longer in the
// project's list reads as none.

export interface ProxyLevel {
  id: string;
  kind: "request" | "folder";
  name: string;
  proxy: NodeProxy;
}

export interface ResolvedProxy {
  proxyId: string | null; // null = direct
  source: Source; // global: from the global default
}

export function resolveProxy(node: ProxyLevel, ancestorsBottomUp: ProxyLevel[], globalDefault: string, known: (id: string) => boolean): ResolvedProxy {
  const global: ResolvedProxy = { proxyId: globalDefault !== "none" && known(globalDefault) ? globalDefault : null, source: { kind: "global" } };
  for (const level of [node, ...ancestorsBottomUp]) {
    const { mode, proxyId } = level.proxy;
    const source: Source = { kind: "node", id: level.id, nodeKind: level.kind, name: level.name };
    if (mode === "none") return { proxyId: null, source };
    if (mode === GLOBAL) return global;
    if (mode === "proxy" && proxyId && known(proxyId)) return { proxyId, source };
    // "inherit", a deleted proxy and unknown modes (newer server?) fall through
  }
  return global;
}

const proxyLevelOf = (n: TreeNode): ProxyLevel => ({ id: n.id, kind: n.kind, name: n.name, proxy: n.proxy });

// A node's effective proxy from the tree store; `own` replaces its stored value.
export function resolveProxyInTree(tree: Tree, id: string, globalDefault: string, known: (id: string) => boolean, own?: NodeProxy): ResolvedProxy | undefined {
  const node = tree.requests.get(id) ?? tree.folders.get(id);
  if (!node) return undefined;
  const self = proxyLevelOf(node);
  return resolveProxy(own ? { ...self, proxy: own } : self, ancestorFolders(tree, node).map(proxyLevelOf), globalDefault, known);
}

// What a node would get with "inherit": the chain above it.
export function resolveProxyParent(tree: Tree, id: string, globalDefault: string, known: (id: string) => boolean): ResolvedProxy | undefined {
  return resolveProxyInTree(tree, id, globalDefault, known, { mode: INHERIT, proxyId: null });
}

// ---- Timeout: follow_redirects-shaped, the value a number ----
//
// Values at each level (a request, then its folders bottom-up):
//   "custom" + ms in range → that many ms, from that node; stop
//   "custom" without a valid ms → treated as "inherit"
//   "global"               → the global default (Settings, seconds); stop
//   "inherit"              → ask the next ancestor; past the root → the global default
// The result is the overall deadline of ONE send (the whole redirect chain).

export const TIMEOUT_MIN_MS = 1000;
export const TIMEOUT_MAX_MS = 600000;

export interface TimeoutLevel {
  id: string;
  kind: "request" | "folder";
  name: string;
  timeout: NodeTimeout;
}

export interface ResolvedTimeout {
  ms: number;
  source: Source; // global: the Settings default
}

const validMs = (ms: number | null | undefined): ms is number =>
  typeof ms === "number" && Number.isInteger(ms) && ms >= TIMEOUT_MIN_MS && ms <= TIMEOUT_MAX_MS;

export function resolveTimeout(node: TimeoutLevel, ancestorsBottomUp: TimeoutLevel[], globalSeconds: number): ResolvedTimeout {
  const global: ResolvedTimeout = { ms: globalSeconds * 1000, source: { kind: "global" } };
  for (const level of [node, ...ancestorsBottomUp]) {
    const { mode, ms } = level.timeout;
    if (mode === GLOBAL) return global;
    if (mode === "custom" && validMs(ms)) return { ms, source: { kind: "node", id: level.id, nodeKind: level.kind, name: level.name } };
    // "inherit", a custom without a value and unknown modes (newer server?) fall through
  }
  return global;
}

const timeoutLevelOf = (n: TreeNode): TimeoutLevel => ({ id: n.id, kind: n.kind, name: n.name, timeout: n.timeout });

// A node's effective timeout from the tree store; `own` replaces its stored value.
export function resolveTimeoutInTree(tree: Tree, id: string, globalSeconds: number, own?: NodeTimeout): ResolvedTimeout | undefined {
  const node = tree.requests.get(id) ?? tree.folders.get(id);
  if (!node) return undefined;
  const self = timeoutLevelOf(node);
  return resolveTimeout(own ? { ...self, timeout: own } : self, ancestorFolders(tree, node).map(timeoutLevelOf), globalSeconds);
}

// What a node would get with "inherit": the chain above it.
export function resolveTimeoutParent(tree: Tree, id: string, globalSeconds: number): ResolvedTimeout | undefined {
  return resolveTimeoutInTree(tree, id, globalSeconds, { mode: INHERIT, ms: null });
}
