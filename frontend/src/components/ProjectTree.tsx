import { createEffect, createMemo, createSignal, For, on, Show } from "solid-js";
import BrandMark from "./BrandMark";
import { createStore, reconcile } from "solid-js/store";
import {
  CreateFolder, CreateRequest, DeleteExample, DuplicateRequest, GetTreeState, ListFolders, ListRequests, PlaceNode, SetTreeState,
} from "../../wailsjs/go/main/App";
import { api } from "../../wailsjs/go/models";
import { handleProblem } from "../authStore";
import { exampleCount, exampleList, exampleOwner, examplesChangedFor, setExampleCounts } from "../examplesStore";
import { buildTree, staleExpanded, Tree, TreeNode } from "../tree";
import { createAndOpen, duplicateAndOpen } from "../treeActions";
import { TreeContext, TreeCtx } from "../treeContext";
import { canUseTreeKeys, navigate, shortcutApplies, treeShortcut, visibleRows } from "../treeNav";
import { createTreeDrag } from "../treeDrag";
import { clearTree, publishTree, treeReloadTick } from "../treeStore";
import ConfirmDialog from "./ConfirmDialog";
import FolderSettingsModal from "./FolderSettingsModal";
import Dropdown from "./Dropdown";
import FormError from "./FormError";
import Icon from "./Icon";
import MethodBadge from "./MethodBadge";
import { Portal } from "solid-js/web";
import TreeItem from "./TreeItem";
import MoveToModal from "./MoveToModal";
import DeleteNodeModal from "./DeleteNodeModal";

interface Props {
  projectId: string;
  refreshTick: number;
  selectedRequestId: string | undefined;
  onOpenRequest: (id: string) => void;
  onOpenExample: (requestId: string, exampleId: string) => void; // its tab, Examples sub-tab
  onCopyAsCurl: (requestId: string) => void;
  // After every successful load: lets open tabs follow renames and deletions.
  onLoaded: (projectId: string, requests: Map<string, { name: string }>) => void;
}

// Left sidebar: the current project's folders & requests. One ListFolders + one
// ListRequests per load; the tree is rebuilt from them after every mutation.
export default function ProjectTree(props: Props) {
  const emptyTree = (): Tree => ({ root: [], folders: new Map(), requests: new Map(), requestCount: 0 });
  const [lookup, setLookup] = createSignal<Tree>(emptyTree());
  // Rendered tree. reconcile keyed by id keeps unchanged nodes identical, so <For> only
  // touches rows that actually changed.
  const [view, setView] = createStore<{ root: TreeNode[] }>({ root: [] });
  const [expanded, setExpanded] = createStore<Record<string, boolean>>({});
  const [loaded, setLoaded] = createSignal(false);
  const [loadError, setLoadError] = createSignal<string>();
  const [rootError, setRootError] = createSignal<string>();
  const [renamingId, setRenamingId] = createSignal<string>();
  const [moving, setMoving] = createSignal<TreeNode>();
  const [deleting, setDeleting] = createSignal<TreeNode>();
  const [deletingExample, setDeletingExample] = createSignal<{ requestId: string; example: api.ExampleSummary }>();
  const [folderSettings, setFolderSettings] = createSignal<string>(); // folder id
  const [selectedId, setSelectedId] = createSignal<string>();
  const [menu, setMenu] = createSignal<{ id: string; x: number; y: number }>();
  let treeEl: HTMLUListElement | undefined;
  let navEl: HTMLElement | undefined;

  // The selection follows the active request tab (opening from anywhere selects it),
  // except that a selected example row of that request stays selected.
  createEffect(on(() => props.selectedRequestId, (id) => {
    const cur = selectedId();
    if (id && !(cur && exampleOwner(cur) === id)) setSelectedId(id);
  }));

  const nodeById = (id: string | undefined): TreeNode | undefined =>
    id ? lookup().folders.get(id) ?? lookup().requests.get(id) : undefined;
  // An example row (a loaded summary under its request).
  const exampleById = (id: string | undefined) => {
    const requestId = id ? exampleOwner(id) : undefined;
    const example = requestId ? exampleList(requestId)?.find((e) => e.id === id) : undefined;
    return requestId && example ? { requestId, example } : undefined;
  };
  const exampleRows = { count: (id: string) => exampleCount(id) ?? 0, list: exampleList };

  const select = (id: string) => {
    setSelectedId(id);
    document.getElementById(`tree-row-${id}`)?.scrollIntoView({ block: "nearest" });
  };

  const reload = async () => {
    const projectId = props.projectId;
    const [folders, requests] = await Promise.all([ListFolders(projectId), ListRequests(projectId)]);
    if (projectId !== props.projectId) return; // switched project meanwhile
    const problem = folders.error ?? requests.error;
    handleProblem(problem);
    setLoadError(problem?.message);
    if (problem) return;
    const tree = buildTree(folders.data, requests.data);
    // The latest counts (chevrons, "Examples (N)"); a cached list that disagrees is dropped.
    setExampleCounts([...tree.requests.values()].map((r) => [r.id, r.exampleCount] as [string, number]));
    setLookup(tree);
    publishTree(tree); // open tabs re-resolve cascading settings from it
    setView("root", reconcile(tree.root, { key: "id" }));
    setLoaded(true);
    // Forget expanded state of folders that no longer exist (deleted here or elsewhere)
    // and of requests that are gone or have no examples left.
    const stale = staleExpanded(Object.keys(expanded).filter((id) => expanded[id]), tree);
    if (stale.length > 0) {
      for (const id of stale) setExpanded(id, undefined!);
      persistExpanded();
    }
    props.onLoaded(projectId, tree.requests);
  };

  const persistExpanded = () => {
    const ids = Object.keys(expanded).filter((id) => expanded[id]);
    void SetTreeState(props.projectId, ids);
  };

  // New project: restore its expanded folders (local UI state), then load the tree.
  // Memo: only a real project change (not a refreshed but equal id) resets the tree.
  const projectId = createMemo(() => props.projectId);
  createEffect(on(projectId, async (projectId) => {
    setLoaded(false);
    clearTree();
    setRenamingId(undefined);
    setSelectedId(props.selectedRequestId);
    setMenu(undefined);
    setView("root", []);
    const ids = await GetTreeState(projectId);
    setExpanded(reconcile(Object.fromEntries(ids.map((id) => [id, true]))));
    await reload();
  }));
  createEffect(on(() => props.refreshTick, () => void reload(), { defer: true }));
  // Something outside the tree saved a node setting (a request's Settings tab).
  createEffect(on(treeReloadTick, () => void reload(), { defer: true }));

  const ctx: TreeCtx = {
    projectId: () => props.projectId,
    tree: lookup,
    isExpanded: (id) => !!expanded[id],
    toggle: (id) => {
      setExpanded(id, (v) => !v);
      persistExpanded();
    },
    expand: (id) => {
      if (expanded[id]) return;
      setExpanded(id, true);
      persistExpanded();
    },
    reload,
    renamingId,
    setRenamingId,
    selectedId,
    select,
    focusTree: () => treeEl?.focus({ preventScroll: true }),
    menu,
    openMenu: (id, x, y) => {
      setSelectedId(id);
      setMenu({ id, x, y });
    },
    closeMenu: () => setMenu(undefined),
    duplicate: async (id) => {
      const problem = await duplicateAndOpen(id, {
        duplicate: DuplicateRequest,
        reload,
        select,
        open: props.onOpenRequest,
      });
      handleProblem(problem);
      setRootError(problem?.message);
    },
    openRequest: props.onOpenRequest,
    draggingId: () => drag.view()?.dragged.id,
    dropIntoId: () => {
      const d = drag.view()?.drop;
      return d?.type === "into" ? d.folderId : undefined;
    },
    consumeDragClick: () => drag.consumeClick(),
    askMove: setMoving,
    askFolderSettings: (id) => setFolderSettings(id),
    askDelete: setDeleting,
    openExample: props.onOpenExample,
    askDeleteExample: (requestId, example) => setDeletingExample({ requestId, example }),
    copyAsCurl: (id) => props.onCopyAsCurl(id),
    create: async (kind, parentId) => {
      const problem = await createAndOpen(kind, parentId, {
        create: () => kind === "folder"
          ? CreateFolder(props.projectId, "New folder", parentId)
          : CreateRequest(props.projectId, "New request", parentId),
        reload,
        expand: (id) => ctx.expand(id),
        select,
        open: props.onOpenRequest,
        rename: setRenamingId,
      });
      handleProblem(problem);
      return problem;
    },
  };

  const modalOpen = () => !!document.querySelector(".modal-backdrop");

  // Keyboard while the tree has focus: arrows/Home/End/Enter navigate, Ctrl+E
  // renames, Del deletes (with the usual confirm), Ctrl+D duplicates a request,
  // Shift+F10 / the menu key open the row menu. Never from the rename input.
  const onTreeKey = (e: KeyboardEvent) => {
    if (!canUseTreeKeys({ modalOpen: modalOpen(), renaming: !!renamingId(), target: e.target as HTMLElement })) return;
    const node = nodeById(selectedId());
    const ex = node ? undefined : exampleById(selectedId());
    const shortcut = treeShortcut(e);
    if (shortcut) {
      e.preventDefault(); // Ctrl+D / Ctrl+E also mean something to the browser
      if (ex) {
        if (!shortcutApplies(shortcut, "example")) return;
        if (shortcut === "rename") setRenamingId(ex.example.id);
        else ctx.askDeleteExample(ex.requestId, ex.example);
        return;
      }
      if (!node || !shortcutApplies(shortcut, node.kind)) return;
      if (shortcut === "rename") setRenamingId(node.id);
      else if (shortcut === "delete") setDeleting(node);
      else void ctx.duplicate(node.id);
      return;
    }
    const rowId = node?.id ?? ex?.example.id;
    if (rowId && (e.key === "ContextMenu" || (e.shiftKey && e.key === "F10"))) {
      e.preventDefault();
      const r = document.getElementById(`tree-row-${rowId}`)?.getBoundingClientRect();
      if (r) ctx.openMenu(rowId, r.left + 24, r.bottom);
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const move = navigate(visibleRows(view.root, ctx.isExpanded, exampleRows), selectedId(), e.key);
    if (!move) return;
    e.preventDefault();
    if (move.type === "select") select(move.id);
    else if (move.type === "expand") ctx.expand(move.id);
    else if (move.type === "collapse" || move.type === "toggle") ctx.toggle(move.id);
    else if (ex) props.onOpenExample(ex.requestId, ex.example.id);
    else props.onOpenRequest(move.id);
  };

  // Tree drag-and-drop: one PlaceNode call per drop (move + reorder composed in Go),
  // then the usual re-fetch.
  const drag = createTreeDrag({
    tree: lookup,
    list: () => treeEl,
    scroller: () => navEl,
    canStart: () => !renamingId() && !modalOpen(),
    expand: (id) => ctx.expand(id),
    drop: async (dragged, args) => {
      const result = await PlaceNode(dragged.kind, props.projectId, dragged.id,
        args.currentParentId, args.targetParentId, args.orderedIds as string[]);
      handleProblem(result.error);
      setRootError(result.error?.message);
      if (!result.error && args.targetParentId) ctx.expand(args.targetParentId);
      await reload();
      select(dragged.id);
    },
  });

  const createAtRoot = async (kind: "folder" | "request") => {
    setRootError((await ctx.create(kind, ""))?.message);
  };

  return (
    <TreeContext.Provider value={ctx}>
      <nav class="tree-sidebar" aria-label="Project tree" ref={navEl}>
        <div class="tree-header">
          <span class="menu-heading">Requests</span>
          <Dropdown triggerLabel="New folder or request" triggerClass="row-menu-trigger add" trigger={<Icon name="plus" />}>
            {(close) => (
              <>
                <button type="button" role="menuitem" class="menu-item" onClick={() => {
                  close();
                  void createAtRoot("folder");
                }}>New folder</button>
                <button type="button" role="menuitem" class="menu-item" onClick={() => {
                  close();
                  void createAtRoot("request");
                }}>New request</button>
              </>
            )}
          </Dropdown>
        </div>
        <FormError message={rootError() || loadError()} />
        <Show when={loaded()} fallback={<Show when={!loadError()}><p class="placeholder small tree-note">Loading…</p></Show>}>
          <Show when={view.root.length > 0} fallback={<div class="tree-start"><BrandMark size={32} class="empty-mark" /><p class="placeholder small tree-note">No requests yet — create one</p></div>}>
            <ul class="tree" role="tree" aria-label="Folders and requests" tabIndex={0} ref={treeEl}
              aria-activedescendant={selectedId() && (nodeById(selectedId()) || exampleById(selectedId())) ? `tree-row-${selectedId()}` : undefined}
              onKeyDown={onTreeKey} onPointerDown={drag.onPointerDown}>
              <For each={view.root}>{(node) => <TreeItem node={node} depth={0} />}</For>
            </ul>
          </Show>
        </Show>
      </nav>
      <Show when={drag.view()}>
        {(v) => (
          <Portal>
            <div class="tree-drag-ghost" aria-hidden="true"
              style={{ transform: `translate(${v().x + 14}px, ${v().y + 8}px)` }}>
              <Show when={v().method} fallback={<Icon name="folder" />}>{(m) => <MethodBadge method={m()} />}</Show>
              <span>{v().label}</span>
            </div>
            <Show when={v().drop?.type === "insert" && v().drop}>
              {(d) => {
                const line = () => d() as { lineY: number; depth: number };
                return (
                  <div class="tree-drop-line" aria-hidden="true" style={{
                    top: `${line().lineY - 1}px`,
                    left: `${v().listLeft + 4 + line().depth * 16}px`,
                    width: `${Math.max(24, v().listWidth - 8 - line().depth * 16)}px`,
                  }} />
                );
              }}
            </Show>
          </Portal>
        )}
      </Show>
      <Show when={folderSettings()}>
        {(id) => <FolderSettingsModal folderId={id()} onSaved={reload} onClose={() => setFolderSettings(undefined)} />}
      </Show>
      <Show when={moving()}>
        {(node) => <MoveToModal node={node()} onClose={() => setMoving(undefined)} />}
      </Show>
      <Show when={deleting()}>
        {(node) => <DeleteNodeModal node={node()} onClose={() => setDeleting(undefined)} />}
      </Show>
      <Show when={deletingExample()}>
        {(d) => (
          <ConfirmDialog title="Delete example"
            message={`Delete the example “${d().example.name}” for everyone on the project?`}
            confirmLabel="Delete example"
            action={() => DeleteExample(d().example.id)}
            onDone={() => {
              select(d().requestId);
              void examplesChangedFor(d().requestId);
            }}
            onClose={() => {
              setDeletingExample(undefined);
              ctx.focusTree();
            }} />
        )}
      </Show>
    </TreeContext.Provider>
  );
}
