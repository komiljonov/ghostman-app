// Rainbow brackets for the jq filter bar (pure; unit-tested in rainbow.test.ts):
// a pair shares the color of its depth; a closer that closes nothing (or the wrong
// bracket) is flagged. Brackets inside strings and # comments are text — except in
// "\( … )", which is jq code again.

export const RAINBOW_COLORS = 5;

export interface Bracket {
  pos: number;
  depth: number; // 0 = outermost; -1 = a closer without its opener
  pair: number; // the position of the other one; -1 = none (still open, or wrong)
}

const CLOSES: Record<string, string> = { ")": "(", "]": "[", "}": "{" };

export function brackets(text: string): Bracket[] {
  const out: Bracket[] = [];
  const open: { index: number; ch: string; string: boolean }[] = []; // string: opened by "\("
  let inString = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (inString) {
      if (c === "\\") {
        i++;
        if (text[i] !== "(") continue;
        open.push({ index: out.length, ch: "(", string: true });
        out.push({ pos: i, depth: open.length - 1, pair: -1 });
        inString = false;
      } else if (c === '"') inString = false;
    } else if (c === '"') inString = true;
    else if (c === "#") {
      const end = text.indexOf("\n", i);
      if (end < 0) break;
      i = end;
    } else if ("([{".includes(c)) {
      open.push({ index: out.length, ch: c, string: false });
      out.push({ pos: i, depth: open.length - 1, pair: -1 });
    } else if (c in CLOSES) {
      const top = open[open.length - 1];
      if (top?.ch !== CLOSES[c]) {
        out.push({ pos: i, depth: -1, pair: -1 });
        continue;
      }
      open.pop();
      out[top.index].pair = i;
      out.push({ pos: i, depth: open.length, pair: out[top.index].pos });
      inString = top.string;
    }
  }
  return out;
}

// The pair next to the cursor (the bracket before it first, as editors do).
export function pairAt(list: Bracket[], cursor: number): [number, number] | null {
  const b = list.find((x) => x.pos === cursor - 1 && x.pair >= 0) ?? list.find((x) => x.pos === cursor && x.pair >= 0);
  return b ? [b.pos, b.pair] : null;
}

// Typing a closer right before the same closer steps over it when that one already
// closes an open bracket (select() was inserted whole; the user still types ")").
export function stepsOver(text: string, cursor: number, typed: string): boolean {
  return typed in CLOSES && text[cursor] === typed
    && brackets(text).some((b) => b.pos === cursor && b.pair >= 0)
    && brackets(text).every((b) => b.pair >= 0);
}
