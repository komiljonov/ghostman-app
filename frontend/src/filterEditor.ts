// The jq filter bar's editor: a single line with rainbow brackets (rainbow.ts) and
// completion. What to suggest is decided in Go (internal/filter/complete.go: jq
// functions, and the keys the response has at the cursor); this shows the popup.
// Tab completes (the first one, or the one picked with the arrows). Enter APPLIES
// the filter unless an option was picked: a finished query is never changed by it.
// Loaded lazily, with codemirror.ts.
import { Compartment, EditorState, Prec, Range, Transaction } from "@codemirror/state";
import { Decoration, DecorationSet, EditorView, keymap, placeholder, tooltips, ViewPlugin, ViewUpdate } from "@codemirror/view";
import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import {
  acceptCompletion, autocompletion, closeCompletion, Completion, CompletionContext, CompletionResult, completionStatus, pickedCompletion,
  selectedCompletionIndex, setSelectedCompletion,
} from "@codemirror/autocomplete";
import { appShortcuts, disabledExt, externalChange, singleLineFilter, theme } from "./codemirror";
import { brackets, pairAt, RAINBOW_COLORS, stepsOver } from "./rainbow";
import { CompletionLike, completionGroups, oneLine } from "./responseFilter";

function decorate(view: EditorView): DecorationSet {
  const list = brackets(view.state.doc.toString());
  const sel = view.state.selection.main;
  const pair = view.hasFocus && sel.empty ? pairAt(list, sel.head) : null;
  const marks: Range<Decoration>[] = list.map((b) => {
    const color = b.depth < 0 ? "cm-bracket-wrong" : `cm-bracket-${(b.depth % RAINBOW_COLORS) + 1}`;
    return Decoration.mark({ class: `cm-bracket ${color}${pair?.includes(b.pos) ? " cm-bracket-pair" : ""}` }).range(b.pos, b.pos + 1);
  });
  return Decoration.set(marks);
}

const rainbow = ViewPlugin.fromClass(class {
  decorations: DecorationSet;
  constructor(view: EditorView) {
    this.decorations = decorate(view);
  }
  update(u: ViewUpdate) {
    if (u.docChanged || u.selectionSet || u.focusChanged) this.decorations = decorate(u.view);
  }
}, { decorations: (v) => v.decorations });

const stepOver = EditorView.inputHandler.of((view, from, to, text) => {
  if (from !== to || !stepsOver(view.state.doc.toString(), from, text)) return false;
  view.dispatch({ selection: { anchor: from + 1 }, userEvent: "select" });
  return true;
});

export interface FilterEditorOptions {
  placeholder: string;
  ariaLabel: string;
  disabled: boolean;
  onChange: (text: string) => void;
  onEnter: (text: string) => void;
  onEscape: () => boolean; // true: handled
  onFocus: () => void;
  complete: (before: string, explicit: boolean) => Promise<CompletionLike>;
}

export interface FilterEditorHandle {
  setDoc: (text: string) => void;
  setDisabled: (disabled: boolean) => void;
  focus: () => void;
  destroy: () => void;
}

export function createFilterEditor(parent: HTMLElement, doc: string, opts: FilterEditorOptions): FilterEditorHandle {
  const source = async (ctx: CompletionContext): Promise<CompletionResult | null> => {
    const r = await opts.complete(ctx.state.sliceDoc(0, ctx.pos), ctx.explicit);
    if (ctx.aborted || r.items.length === 0) return null;
    const rest = /^\w*/.exec(ctx.state.sliceDoc(ctx.pos))![0].length; // the rest of the word is replaced too
    const groups = completionGroups(r.items);
    return {
      from: ctx.pos - r.replace,
      to: ctx.pos + rest,
      filter: false, // Go's order
      options: r.items.map((it): Completion => ({
        label: it.label,
        displayLabel: it.back > 0 ? `${it.label}(…)` : it.label,
        detail: it.detail,
        section: groups?.(it),
        apply: (view, c, from, to) => {
          const call = it.back > 0 && view.state.sliceDoc(to, to + 1) === "("; // the parentheses are there already
          const insert = call ? it.label : it.insert;
          view.dispatch({
            changes: { from, to, insert },
            selection: { anchor: from + insert.length + (call ? 1 : -it.back) },
            annotations: pickedCompletion.of(c),
            userEvent: "input.complete",
            scrollIntoView: true,
          });
        },
      })),
    };
  };
  const off = new Compartment();
  const view = new EditorView({
    parent,
    state: EditorState.create({
      doc: oneLine(doc),
      extensions: [
        appShortcuts,
        Prec.highest(keymap.of([
          {
            key: "Tab",
            run: (v) => {
              if (completionStatus(v.state) !== "active") return false; // moves the focus, as in any field
              if ((selectedCompletionIndex(v.state) ?? -1) < 0) v.dispatch({ effects: setSelectedCompletion(0) });
              return acceptCompletion(v) || true;
            },
          },
          {
            key: "Enter",
            run: (v) => {
              if ((selectedCompletionIndex(v.state) ?? -1) >= 0 && acceptCompletion(v)) return true;
              closeCompletion(v);
              opts.onEnter(v.state.doc.toString());
              return true;
            },
          },
        ])),
        autocompletion({
          override: [source], selectOnOpen: false, activateOnTypingDelay: 50, interactionDelay: 0, icons: false, maxRenderedOptions: 100,
        }),
        tooltips({ parent: document.body }), // never clipped by the pane
        history(),
        keymap.of([
          { key: "Escape", run: () => opts.onEscape(), stopPropagation: true },
          ...defaultKeymap.filter((b) => b.key !== "Enter" && b.key !== "Escape"),
          ...historyKeymap,
        ]),
        singleLineFilter,
        stepOver,
        rainbow,
        placeholder(opts.placeholder),
        off.of(opts.disabled ? disabledExt : []),
        theme,
        EditorView.updateListener.of((u) => {
          if (u.docChanged && !u.transactions.some((tr) => tr.annotation(externalChange))) opts.onChange(u.state.doc.toString());
          if (u.focusChanged && u.view.hasFocus) opts.onFocus();
        }),
        EditorView.contentAttributes.of({ "aria-label": opts.ariaLabel, spellcheck: "false", autocapitalize: "off" }),
      ],
    }),
  });
  return {
    setDoc: (text) => {
      const next = oneLine(text);
      if (view.state.doc.toString() === next) return;
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: next },
        annotations: [externalChange.of(true), Transaction.addToHistory.of(false)],
      });
    },
    setDisabled: (d) => view.dispatch({ effects: off.reconfigure(d ? disabledExt : []) }),
    focus: () => {
      view.focus();
      view.dispatch({ selection: { anchor: view.state.doc.length } });
    },
    destroy: () => view.destroy(),
  };
}
