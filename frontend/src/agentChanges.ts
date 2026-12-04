// What the UI does when an agent changed something through the MCP server
// (Go emits "agent:changed" with an AgentChange). Pure rules, unit tested in
// agentChanges.test.ts; MainScreen applies the plan.

export interface AgentChange {
  kinds: string[]; // tree | envs | proxies | examples | workspace | history
  request_ids: string[]; // requests whose stored contents changed
  deleted_ids: string[]; // requests / folders / environments / proxies / examples that are gone
}

export interface OpenTab {
  key: string;
  kind: string;
  id: string;
  name: string;
  unsaved: boolean; // edits not saved yet (pending, saving or failed)
}

export interface AgentPlan {
  refetch: boolean; // the usual refresh: workspace, tree, environments, proxies, examples
  history: boolean; // an open History list re-fetches
  reload: string[]; // request tabs reloaded from the server (no unsaved edits)
  keepDraft: string[]; // request tabs with unsaved edits: the draft stays, a notice offers Reload
  closed: string[]; // names of tabs that close because their item is gone
}

// Tab kinds whose item an agent can delete (the tab closes with the re-fetch).
const DELETABLE = new Set(["request", "env", "proxy"]);

export function planAgentChange(c: AgentChange, tabs: OpenTab[]): AgentPlan {
  const deleted = new Set(c.deleted_ids ?? []);
  const changed = new Set(c.request_ids ?? []);
  const plan: AgentPlan = {
    refetch: (c.kinds ?? []).some((k) => k !== "history"),
    history: (c.kinds ?? []).includes("history"),
    reload: [], keepDraft: [], closed: [],
  };
  for (const t of tabs) {
    if (DELETABLE.has(t.kind) && deleted.has(t.id)) {
      plan.closed.push(t.name || "untitled");
      continue;
    }
    if (t.kind !== "request" || !changed.has(t.id)) continue;
    (t.unsaved ? plan.keepDraft : plan.reload).push(t.id);
  }
  return plan;
}

export function closedNotice(names: string[]): string | undefined {
  if (names.length === 0) return undefined;
  if (names.length === 1) return `“${names[0]}” was deleted by an agent — its tab was closed.`;
  return `${names.length} open items were deleted by an agent — their tabs were closed.`;
}

export const SERVER_CHANGED_NOTICE = "An agent changed this request on the server. Your unsaved edits are kept.";
