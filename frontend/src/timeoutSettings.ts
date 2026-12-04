// The request-timeout setting's UI rules (pure; unit-tested in timeoutSettings.test.ts):
// the request Settings tab and the folder Settings… modal show the same row —
// Inherit (with what it resolves to) | Use global | Custom (seconds) — with live
// labels over the tree store and the global default. Resolution itself is
// settingsResolver.resolveTimeout; Go enforces the deadline and names the source.
import {
  resolveTimeoutInTree, resolveTimeoutParent, ResolvedTimeout, Source,
  TIMEOUT_MAX_MS, TIMEOUT_MIN_MS,
} from "./settingsResolver";
import type { NodeTimeout, Tree } from "./tree";

export type TimeoutMode = "inherit" | "global" | "custom";

export const TIMEOUT_MIN_SECONDS = TIMEOUT_MIN_MS / 1000;
export const TIMEOUT_MAX_SECONDS = TIMEOUT_MAX_MS / 1000;
export const TIMEOUT_DEFAULT_SECONDS = 30;

// 5000 → "5s", 1500 → "1.5s", 90000 → "90s".
export const formatSeconds = (ms: number) => `${Math.round(ms / 100) / 10}s`;

// "30s (global)" / "5s (from folder ‘slow-reports’)" / "5s (this request)".
export function describeTimeout(r: ResolvedTimeout): string {
  const s = r.source;
  const where = s.kind === "node" ? (s.nodeKind === "folder" ? `from folder ‘${s.name}’` : "this request") : "global";
  return `${formatSeconds(r.ms)} (${where})`;
}

// The source as Go puts it in the timeout error: "request timed out after 5s (<this>)".
export function errorSource(s: Source): string {
  if (s.kind === "node") return s.nodeKind === "folder" ? `set on folder '${s.name}'` : "set on this request";
  return "global default";
}

// The node's own value as the row shows it: a custom without a valid value
// IS inherit (that is how it resolves).
export function shownTimeout(own: NodeTimeout): { mode: TimeoutMode; seconds: number | null } {
  if (own.mode === "global") return { mode: "global", seconds: null };
  if (own.mode === "custom" && own.ms !== null && own.ms >= TIMEOUT_MIN_MS && own.ms <= TIMEOUT_MAX_MS) {
    return { mode: "custom", seconds: own.ms / 1000 };
  }
  return { mode: "inherit", seconds: null };
}

export interface TimeoutOption {
  mode: TimeoutMode;
  label: string;
}

// The three choices with their live labels for a node.
export function timeoutOptions(tree: Tree, id: string, globalSeconds: number): TimeoutOption[] {
  const parent = resolveTimeoutParent(tree, id, globalSeconds) ?? { ms: globalSeconds * 1000, source: { kind: "global" as const } };
  return [
    { mode: "inherit", label: `Inherit from parent — currently: ${describeTimeout(parent)}` },
    { mode: "global", label: `Use global setting — currently: ${formatSeconds(globalSeconds * 1000)}` },
    { mode: "custom", label: "Custom" },
  ];
}

// The node's effective timeout (what a send uses); `own` = a draft value.
export function effectiveTimeout(tree: Tree, id: string, globalSeconds: number, own?: NodeTimeout): ResolvedTimeout {
  return resolveTimeoutInTree(tree, id, globalSeconds, own) ?? { ms: globalSeconds * 1000, source: { kind: "global" } };
}

// The node's stored value from the tree.
export function ownTimeout(tree: Tree, id: string): NodeTimeout {
  const node = tree.requests.get(id) ?? tree.folders.get(id);
  return node?.timeout ?? { mode: "inherit", ms: null };
}

// The override dot: anything but inherit.
export const timeoutOverrides = (own: NodeTimeout) => shownTimeout(own).mode !== "inherit";

// A seconds field's text → whole seconds in range, or an error for the hint.
export function parseSeconds(text: string): { seconds: number } | { error: string } {
  const t = text.trim();
  if (!/^\d+$/.test(t)) return { error: `Enter whole seconds, ${TIMEOUT_MIN_SECONDS}–${TIMEOUT_MAX_SECONDS}` };
  const n = Number(t);
  if (n < TIMEOUT_MIN_SECONDS || n > TIMEOUT_MAX_SECONDS) return { error: `Between ${TIMEOUT_MIN_SECONDS} and ${TIMEOUT_MAX_SECONDS} seconds` };
  return { seconds: n };
}

// A choice from the row → what to save. Custom needs seconds: the typed value,
// else what the node resolves to now (so switching to Custom changes nothing yet).
export function choiceToSave(mode: TimeoutMode, seconds: number | null, fallbackMs: number): NodeTimeout {
  if (mode !== "custom") return { mode, ms: null };
  const ms = seconds !== null ? seconds * 1000 : Math.min(TIMEOUT_MAX_MS, Math.max(TIMEOUT_MIN_MS, Math.round(fallbackMs / 1000) * 1000));
  return { mode: "custom", ms };
}

export const sameTimeout = (a: NodeTimeout, b: NodeTimeout) => a.mode === b.mode && (a.mode !== "custom" || a.ms === b.ms);
