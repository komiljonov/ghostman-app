import { createEffect, createMemo, createSignal, Match, on, onCleanup, onMount, Show, Switch } from "solid-js";
import { showUpdatePopup, updateAvailable } from "../updateStore";
import { registerReleaseNotes } from "../releaseNotesLink";
import ReleaseNotesView from "./ReleaseNotesView";
import BrandMark from "./BrandMark";
import { ConfirmQuit, ListMyInvitations, LoadWorkspace, Logout, SelectProject, SelectTeam } from "../../wailsjs/go/main/App";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import { api, importer, main, workspace } from "../../wailsjs/go/models";
import { handleProblem, setAuthState } from "../authStore";
import { createTabsController } from "../tabsController";
import { envContext, loadEnvContext, refreshEnvContext } from "../envStore";
import { canSendShortcut, canUseTabShortcut, shortcutAction } from "../tabModel";
import { runShortcut, setShortcutHandlers } from "../shortcuts";
import TeamSwitcher from "./TeamSwitcher";
import ProjectSwitcher from "./ProjectSwitcher";
import ProfileMenu from "./ProfileMenu";
import ProjectSidebar from "./ProjectSidebar";
import Icon from "./Icon";
import { AgentChange, closedNotice, planAgentChange } from "../agentChanges";
import { agentAccess } from "../agentStore";
import { indicatorTitle } from "../agentAccess";
import { flashNotice } from "../noticeStore";
import { historyChanged } from "../historyStore";
import ProjectTree from "./ProjectTree";
import { MigrateLegacyRequestSettings } from "../../wailsjs/go/main/App";
import { redirectDefault } from "../redirectDefault";
import { resolveFollow } from "../requestSettings";
import { effectiveAuthOf } from "../auth";
import { currentTree } from "../treeStore";
import { scriptChain } from "../scriptChain";
import { effectiveProxy } from "../proxySettings";
import { effectiveTimeout, errorSource } from "../timeoutSettings";
import { timeoutDefault } from "../timeoutDefault";
import { loadProxies, proxies, proxiesLoaded, proxyGlobal, reloadProxies } from "../proxyStore";
import ProxyView from "./ProxyView";
import SidebarResizer from "./SidebarResizer";
import TeamSettingsView from "./TeamSettingsView";
import ProjectSettingsView from "./ProjectSettingsView";
import InvitationsView from "./InvitationsView";
import EditorGroups from "./EditorGroups";
import EnvSwitcher from "./EnvSwitcher";
import EnvListView from "./EnvListView";
import EnvVariablesView from "./EnvVariablesView";
import HistoryView from "./HistoryView";
import { publishProjectId } from "../workspaceStore";
import RequestEditor from "./RequestEditor";
import ImportModal from "./ImportModal";
import ImportReport from "./ImportReport";
import SidebarPanels from "./SidebarPanels";
import WebhookView from "./WebhookView";
import { flushWebhookEdits, markSeen, reloadWebhooks, resetWebhooks, syncFeeds, webhooks, webhooksLoaded } from "../webhookStore";
import { refreshExampleLists } from "../examplesStore";
import { loadRecentHeaderKeys } from "../headerKeysStore";
import { copyAsCurl } from "../codegenStore";
import AppNotice from "./AppNotice";
import { DEFAULT_BODY_CHOICE, DEFAULT_HISTORY_CHOICE } from "../viewChoice";

interface Props {
  // "agent": open Settings at Agent access (the top-bar indicator).
  onOpenSettings: (section?: "agent") => void;
}

// "editor" shows the open tabs — requests and environments — or the empty state.
type Pane = "editor" | "team-settings" | "project-settings" | "invitations";

// App shell (Postman-style): top bar with team/project switchers and profile menu,
// left sidebar for the project tree, main pane for whatever is open. The Go side
// owns the current team/project (persisted, validated on every load); this only
// renders the snapshot it returns and re-fetches after every change.
export default function MainScreen(props: Props) {
  const [ws, setWs] = createSignal<workspace.Workspace>();
  const [wsError, setWsError] = createSignal<string>();
  const [pane, setPane] = createSignal<Pane>("editor");
  const [invitations, setInvitations] = createSignal<api.MyInvitation[]>();
  const [invitationsError, setInvitationsError] = createSignal<string>();
  const [loggingOut, setLoggingOut] = createSignal(false);
  // Bumped on every refresh so open views re-fetch their own data too.
  const [refreshTick, setRefreshTick] = createSignal(0);
  // Bumped when a save changed something the tree shows (method badge).
  const [treeTick, setTreeTick] = createSignal(0);
  // Postman import: the modal, then its report (always shown once an import ran).
  const [importing, setImporting] = createSignal(false);
  const [importReport, setImportReport] = createSignal<importer.Report>();

  const teamId = () => ws()?.team_id ?? "";
  // A memo, so that refreshing the workspace (a new ws object with the same project)
  // does not look like a project switch to what depends on it (the tabs controller).
  const projectId = createMemo(() => ws()?.project_id ?? "");
  const currentProject = () => ws()?.projects.find((p) => p.id === projectId());

  // One tabs controller per selected project. Switching project disposes the old
  // one, which flushes its pending autosaves first.
  const tabs = createMemo(on(projectId, (id) => {
    if (!id) return undefined;
    const controller = createTabsController(id, {
      onTreeStale: () => setTreeTick((n) => n + 1),
      // Cascading follow_redirects, resolved from the tree store + the global value.
      followRedirects: (requestId) => resolveFollow(currentTree(), requestId, redirectDefault()).value,
      scriptFolders: (requestId) => scriptChain(currentTree(), requestId),
      // Cascading proxy: the tree store + the project's proxies + the global default.
      proxy: (requestId) => effectiveProxy(currentTree(), requestId, proxyGlobal(), proxies()).proxyId,
      // Cascading timeout: the tree store + the global default (Settings).
      timeout: (requestId) => {
        const r = effectiveTimeout(currentTree(), requestId, timeoutDefault());
        return { ms: r.ms, source: errorSource(r.source) };
      },
      // Cascading auth: the tab's own draft config, then its folders (tree store).
      auth: (requestId, own) => effectiveAuthOf(currentTree(), requestId, own),
    });
    void controller.restore();
    onCleanup(() => controller.dispose());
    return controller;
  }));

  // The env switcher / highlighting follow the selected project.
  createEffect(on(projectId, (id) => {
    publishProjectId(id);
    void loadEnvContext(id);
    void loadProxies(id);
    void loadRecentHeaderKeys(id); // header key completion: this project's recent keys
  }));
  // Proxy tabs follow the proxy list: renames relabel, deletes close.
  createEffect(() => {
    const t = tabs();
    const list = proxies();
    if (t && t.state.restored && proxiesLoaded()) t.syncWithProxies(list);
  });
  // "Open original request" needs the current tree's request ids.
  const requestIds = createMemo(() => new Set(currentTree().requests.keys()));

  // Env tabs follow the environment list: renames relabel, deletes close.
  createEffect(() => {
    const ctx = envContext();
    const t = tabs();
    if (ctx && t && t.state.restored) t.syncWithEnvs(ctx.environments);
  });

  const openEnvTab = (id: string, name: string) => {
    tabs()?.openEnv(id, name);
    setPane("editor");
  };
  const openEnvList = () => {
    tabs()?.openEnvList();
    setPane("editor");
  };
  // Settings → About → Release notes opens the tab (registered while logged in).
  onMount(() => {
    registerReleaseNotes(() => {
      tabs()?.openChangelog();
      setPane("editor");
    });
    onCleanup(() => registerReleaseNotes(undefined));
  });
  const openHistory = () => {
    tabs()?.openHistory();
    setPane("editor");
  };
  const openRequest = (id: string) => {
    tabs()?.open(id);
    setPane("editor");
  };
  const openExample = (requestId: string, exampleId: string) => {
    tabs()?.openExample(requestId, exampleId);
    setPane("editor");
  };
  const openProxy = (id: string, name: string) => {
    tabs()?.openProxy(id, name);
    setPane("editor");
  };
  const openWebhook = (id: string, name: string) => {
    tabs()?.openWebhook(id, name);
    setPane("editor");
  };

  // Webhook tabs: every open one is polled (webhookStore), they follow the
  // endpoint list (renames relabel, deletes close), and a visible one has nothing
  // unseen. An endpoint deleted elsewhere answers 404: its tab closes with a notice.
  const [hookNotice, setHookNotice] = createSignal<string>();
  createEffect(() => {
    const t = tabs();
    const ids = t ? t.webhookIds() : [];
    syncFeeds(ids, {
      visible: (id) => pane() === "editor" && !!t?.isVisible({ kind: "webhook", id }),
      onGone: (id) => {
        const tab = t?.tabByKey(`webhook:${id}`);
        if (tab) void t!.close(tab.key);
        setHookNotice(`Tunnel “${tab?.name || "?"}” no longer exists — its tab was closed.`);
        void reloadWebhooks();
      },
    });
  });
  createEffect(() => {
    const t = tabs();
    if (!t || pane() !== "editor") return;
    for (const id of t.webhookIds()) if (t.isVisible({ kind: "webhook", id })) markSeen(id);
  });
  createEffect(() => {
    const t = tabs();
    const list = webhooks();
    if (t && t.state.restored && webhooksLoaded()) t.syncWithWebhooks(list);
  });
  onCleanup(() => resetWebhooks());

  // Keyboard shortcuts, active regardless of focus: Ctrl/Cmd+Enter sends the active
  // request tab; Ctrl+Tab / Ctrl+Shift+Tab cycle tabs in bar order; Ctrl/Cmd+W closes
  // the active tab. One window-level handler; CodeMirror has its own highest-
  // precedence bindings to the same actions (and marks the event handled, so the
  // action never runs twice). All are no-ops while a modal is open.
  const modalOpen = () => !!document.querySelector(".modal-backdrop");
  const tabsUsable = () => pane() === "editor" && canUseTabShortcut({ modalOpen: modalOpen(), tabCount: tabs()?.state.tabs.length ?? 0 });
  setShortcutHandlers({
    send: () => {
      const t = tabs();
      const active = t?.active();
      if (!t || !active || pane() !== "editor") return;
      if (!canSendShortcut({ activeKind: active.kind, modalOpen: modalOpen(), sending: active.sending })) return;
      void t.send(active.id);
    },
    next: () => tabsUsable() && tabs()!.cycle(1),
    prev: () => tabsUsable() && tabs()!.cycle(-1),
    close: () => {
      const key = tabs()?.activeKey();
      if (tabsUsable() && key) void tabs()!.close(key);
    },
    // Ctrl/Cmd+\: the active tab moves into a new group on the right.
    split: () => {
      const key = tabs()?.activeKey();
      if (tabsUsable() && key) tabs()!.split(key, "right");
    },
    ...Object.fromEntries(Array.from({ length: 9 }, (_, i) => [
      `focus${i + 1}`, () => tabsUsable() && tabs()!.focusGroupAt(i + 1),
    ])),
  });
  // One time after the update: old local per-request redirect overrides move to
  // the server — a single attempt; a failure is just shown.
  const [migrationError, setMigrationError] = createSignal<string>();
  onMount(async () => {
    const result = await MigrateLegacyRequestSettings();
    if (result.data.pushed > 0) setTreeTick((n) => n + 1);
    setMigrationError(result.error?.message);
  });

  onMount(() => {
    const onKey = (e: KeyboardEvent) => {
      const action = shortcutAction(e);
      if (!action || e.defaultPrevented) return; // handled already (by a CodeMirror binding)
      e.preventDefault(); // the webview must not act on Ctrl+W / Ctrl+Tab itself
      runShortcut(action);
    };
    window.addEventListener("keydown", onKey);
    onCleanup(() => {
      window.removeEventListener("keydown", onKey);
      setShortcutHandlers({});
    });
  });

  // Closing the window: Go asks us to flush autosaves first, then we confirm.
  onMount(() => {
    const off = EventsOn("app:before-close", async () => {
      await tabs()?.flushAll().catch(() => undefined);
      await flushWebhookEdits().catch(() => undefined);
      void ConfirmQuit();
    });
    onCleanup(off);
  });

  // Views tied to a team/project close when that selection changes (switch or fallback).
  const apply = (result: main.WorkspaceResult) => {
    handleProblem(result.error);
    setWsError(result.error?.message);
    if (!result.data) return;
    const prev = ws();
    if (prev && prev.team_id !== result.data.team_id && (pane() === "team-settings" || pane() === "project-settings")) {
      setPane("editor");
    }
    if (prev && prev.project_id !== result.data.project_id && pane() === "project-settings") setPane("editor");
    setWs(result.data);
  };

  const reloadWorkspace = async () => apply(await LoadWorkspace());

  const refreshInvitations = async () => {
    const result = await ListMyInvitations();
    handleProblem(result.error);
    setInvitationsError(result.error?.message);
    if (!result.error) setInvitations(result.data);
  };

  const refresh = async () => {
    refreshExampleLists(); // the tree's loaded example rows re-fetch (shown until the answer)
    setRefreshTick((n) => n + 1);
    await Promise.all([reloadWorkspace(), refreshInvitations(), refreshEnvContext(), reloadProxies()]);
  };

  const selectTeam = async (id: string) => {
    apply(await SelectTeam(id));
    setPane("editor");
  };
  const selectProject = async (id: string) => apply(await SelectProject(id));

  // An agent changed something through the MCP server (agent_access.go): the
  // same re-fetch as after our own edits; open request tabs reload (or keep
  // unsaved edits behind a notice); tabs of deleted items close with a notice.
  onMount(() => {
    const off = EventsOn("agent:changed", (change: AgentChange) => {
      const t = tabs();
      const plan = planAgentChange(change, t?.openTabsForAgent() ?? []);
      if (plan.history) historyChanged();
      for (const id of plan.reload) void t?.reloadFromServer(id);
      for (const id of plan.keepDraft) t?.markServerChanged(id);
      const notice = closedNotice(plan.closed);
      if (notice) flashNotice(notice);
      if (plan.refetch) void refresh();
    });
    onCleanup(off);
  });

  // Coming back to the window is the natural "refresh" moment for an online-only client.
  const onFocus = () => void refresh();
  onMount(() => {
    void refresh();
    window.addEventListener("focus", onFocus);
  });
  onCleanup(() => window.removeEventListener("focus", onFocus));

  const logout = async () => {
    setLoggingOut(true);
    try {
      setAuthState(await Logout());
    } finally {
      setLoggingOut(false);
    }
  };

  const emptyText = () => {
    if (ws() === undefined) return "Loading…";
    if (!teamId()) return "Create a team to get started: Team ▾ → + New team.";
    return "Open a request from the sidebar.";
  };

  return (
    <div class="main-screen">
      <header class="topbar">
        <div class="topbar-left">
          <span class="brand"><BrandMark size={20} /><span class="wordmark">ghostman</span></span>
          <TeamSwitcher
            teams={ws()?.teams ?? []}
            currentId={teamId()}
            onOpen={refresh}
            onSelect={selectTeam}
            onCreated={selectTeam}
            onOpenSettings={() => setPane("team-settings")}
          />
          <span class="topbar-sep">/</span>
          <ProjectSwitcher
            teamId={teamId()}
            projects={ws()?.projects ?? []}
            isOwner={!!ws()?.teams.find((t) => t.id === teamId())?.is_owner}
            currentId={projectId()}
            onOpen={refresh}
            onSelect={selectProject}
            onCreated={selectProject}
            onOpenSettings={() => setPane("project-settings")}
          />

          <button type="button" class="icon-button" title="Refresh from server" aria-label="Refresh"
            onClick={() => void refresh()}>↻</button>
        </div>
        <div class="topbar-right">
        <Show when={agentAccess()?.running}>
          <button type="button" class="agent-indicator" title={indicatorTitle(agentAccess()!.port)}
            aria-label="Agent access is on — open its settings" onClick={() => props.onOpenSettings("agent")}>
            <span class="agent-indicator-dot" />MCP
          </button>
        </Show>
        <EnvSwitcher disabled={!projectId()} onEdit={openEnvTab} onManage={openEnvList} />
        <ProfileMenu
          invitationCount={invitations()?.length ?? 0}
          loggingOut={loggingOut()}
          onOpen={refreshInvitations}
          onInvitations={() => {
            setPane("invitations");
            void refreshInvitations();
          }}
          onHistory={openHistory}
          historyDisabled={!projectId()}
          onImport={() => setImporting(true)}
          importDisabled={!projectId()}
          onSettings={() => props.onOpenSettings()}
          updateVersion={updateAvailable()?.version}
          onUpdate={showUpdatePopup}
          onLogout={logout}
        />
        </div>
      </header>
      <Show when={importing() && projectId()}>
        <ImportModal projectId={projectId()} projectName={currentProject()?.name ?? "this project"}
          onClose={() => setImporting(false)}
          onImported={(report) => {
            setImporting(false);
            setImportReport(report);
            // Server data is never patched locally: re-fetch what the import created.
            setTreeTick((n) => n + 1);
            void refreshEnvContext();
          }} />
      </Show>
      <Show when={importReport()}>
        {(r) => <ImportReport report={r()} onClose={() => setImportReport(undefined)} />}
      </Show>
      <Show when={wsError()}>
        <p class="form-error banner">{wsError()}</p>
      </Show>
      <Show when={hookNotice()}>
        <p class="banner banner-dismissible banner-info" role="status">
          <span>{hookNotice()}</span>
          <button type="button" class="icon-button" aria-label="Dismiss" onClick={() => setHookNotice(undefined)}>
            <Icon name="close" size={14} />
          </button>
        </p>
      </Show>
      <Show when={migrationError()}>
        <p class="form-error banner banner-dismissible" role="alert">
          <span>{migrationError()}</span>
          <button type="button" class="icon-button" aria-label="Dismiss" onClick={() => setMigrationError(undefined)}>
            <Icon name="close" size={14} />
          </button>
        </p>
      </Show>
      <div class="shell">
        <Show when={currentProject()} fallback={<ProjectSidebar />}>
          {(project) => (
            <aside class="sidebar sidebar-stack">
              <ProjectTree
                projectId={project().id}
                refreshTick={refreshTick() + treeTick()}
                selectedRequestId={pane() === "editor" ? tabs()?.activeRequestId() : undefined}
                onOpenRequest={openRequest}
                onOpenExample={openExample}
                onCopyAsCurl={(id) => {
                  const c = tabs();
                  // An open tab: its current draft; else the saved request with its own auth.
                  if (c) void copyAsCurl((gen) => c.generateCode(id, gen, currentTree().requests.get(id)?.auth));
                }}
                onLoaded={(pid, requests) => {
                  if (pid === projectId()) tabs()?.syncWithTree(requests);
                }}
              />
              <SidebarPanels projectId={project().id} refreshTick={refreshTick()} onOpenWebhook={openWebhook}
                onOpenProxy={openProxy} isOpen={(key) => !!tabs()?.tabByKey(key)} />
            </aside>
          )}
        </Show>
        <SidebarResizer />
        <section class="pane">
          <Switch fallback={<div class="empty-pane"><BrandMark size={48} class="empty-mark" /><p class="placeholder">{emptyText()}</p></div>}>
            <Match when={pane() === "team-settings" && teamId()}>
              {(id) => (
                <TeamSettingsView
                  teamId={id()}
                  refreshTick={refreshTick()}
                  onTeamChanged={() => void reloadWorkspace()}
                  onTeamGone={() => {
                    setPane("editor");
                    void refresh();
                  }}
                />
              )}
            </Match>
            <Match when={pane() === "project-settings" && currentProject()}>
              {(project) => (
                <ProjectSettingsView
                  teamId={teamId()}
                  project={project()}
                  projects={ws()?.projects ?? []}
                  refreshTick={refreshTick()}
                  onChanged={() => void reloadWorkspace()}
                  onDeleted={() => {
                    setPane("editor");
                    void reloadWorkspace();
                  }}
                />
              )}
            </Match>
            <Match when={pane() === "invitations"}>
              <InvitationsView
                invitations={invitations()}
                error={invitationsError()}
                onChanged={refreshInvitations}
                onAccepted={async (id) => {
                  await refreshInvitations();
                  await selectTeam(id);
                }}
              />
            </Match>
            <Match when={pane() === "editor" && tabs() && tabs()!.state.tabs.length > 0 && tabs()}>
              {(controller) => (
                <div class="editor-area">
                  <EditorGroups controller={controller()} renderTab={(tab) => (
                      <Switch>
                        <Match when={tab.kind === "request"}>
                          <RequestEditor tab={tab} controller={controller()} />
                        </Match>
                        <Match when={tab.kind === "env"}>
                          <EnvVariablesView envId={tab.id} />
                        </Match>
                        <Match when={tab.kind === "env_list"}>
                          <EnvListView projectId={projectId()} onOpenEnv={openEnvTab} />
                        </Match>
                        <Match when={tab.kind === "history"}>
                          <HistoryView projectId={projectId()} requestIds={requestIds()} onOpenRequest={openRequest}
                            view={tab.historyView ?? DEFAULT_HISTORY_CHOICE}
                            onView={(patch) => controller().viewByKey(tab.key, (t) => (t.historyView = { ...(t.historyView ?? DEFAULT_HISTORY_CHOICE), ...patch }))} />
                        </Match>
                        <Match when={tab.kind === "changelog"}>
                          <ReleaseNotesView />
                        </Match>
                        <Match when={tab.kind === "proxy"}>
                          <ProxyView proxyId={tab.id} />
                        </Match>
                        <Match when={tab.kind === "webhook"}>
                          <WebhookView webhookId={tab.id} onOpenRequest={openRequest}
                            view={tab.captureView ?? DEFAULT_BODY_CHOICE}
                            onView={(patch) => controller().viewByKey(tab.key, (t) => (t.captureView = { ...(t.captureView ?? DEFAULT_BODY_CHOICE), ...patch }))} />
                        </Match>
                      </Switch>
                  )} />
                </div>
              )}
            </Match>
          </Switch>
        </section>
      </div>
      <AppNotice />
    </div>
  );
}
