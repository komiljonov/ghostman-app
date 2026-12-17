// "Decode \u" in the response Pretty view (live pane, History, Examples, captures): \uXXXX escapes
// inside JSON strings are shown as the characters they stand for — `"\u0422\u0435"` reads `"Те"`.
// Display only, a deliberate view-layer transform of text already on screen (like jsonFold.ts): the
// stored / saved / copied-as-Raw body is untouched, and the result is the SAME JSON (parsing it gives
// the same value), so folding, search and structure keep working on it.
//
// Kept escaped on purpose: " and \ (they would end / escape the string), control and format
// characters, separators other than the plain space (U+00A0, U+200B, U+2028 … look like nothing or
// break lines — exactly what someone reading escapes may be hunting for), private-use / unassigned code
// points, lone surrogates and malformed escapes. A surrogate pair (emoji) becomes its one character.
// Text outside string literals is never touched (valid JSON has no \u there anyway).

const hidden = /^[\p{C}\p{Z}]$/u;

function hex4(s: string, at: number): number {
  if (at + 4 > s.length) return -1;
  const h = s.slice(at, at + 4);
  return /^[0-9a-fA-F]{4}$/.test(h) ? parseInt(h, 16) : -1;
}

function showable(cp: number): boolean {
  if (cp === 0x22 || cp === 0x5c) return false;
  if (cp >= 0xd800 && cp <= 0xdfff) return false; // a lone surrogate
  const ch = String.fromCodePoint(cp);
  return ch === " " || !hidden.test(ch);
}

export function decodeJsonEscapes(text: string): string {
  if (!text.includes("\\u")) return text;
  let out = "";
  let last = 0;
  let inString = false;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c === 10) {
      inString = false; // JSON strings never span lines; a cut-off (truncated) text recovers here
      continue;
    }
    if (!inString) {
      if (c === 34) inString = true;
      continue;
    }
    if (c === 34) {
      inString = false;
      continue;
    }
    if (c !== 92) continue;
    if (text[i + 1] !== "u") {
      i++; // \" \\ \n …: the escaped character is not a delimiter
      continue;
    }
    const hi = hex4(text, i + 2);
    if (hi < 0) {
      i++;
      continue;
    }
    let cp = hi;
    let len = 6;
    if (hi >= 0xd800 && hi <= 0xdbff && text[i + 6] === "\\" && text[i + 7] === "u") {
      const lo = hex4(text, i + 8);
      if (lo >= 0xdc00 && lo <= 0xdfff) {
        cp = 0x10000 + ((hi - 0xd800) << 10) + (lo - 0xdc00);
        len = 12;
      }
    }
    if (showable(cp)) {
      out += text.slice(last, i) + String.fromCodePoint(cp);
      last = i + len;
    }
    i += len - 1;
  }
  return last === 0 ? text : out + text.slice(last);
}

// What a body viewer shows: decoded only in the Pretty view with the preference on.
export const shownBody = (text: string, pretty: boolean, decode: boolean) =>
  pretty && decode ? decodeJsonEscapes(text) : text;

// The toolbar checkbox: never hidden (CLAUDE.md), disabled with the reason outside Pretty.
export function decodeAvailability(pretty: boolean): { enabled: boolean; title: string } {
  return pretty
    ? { enabled: true, title: "Show \\uXXXX escapes in strings as the characters they stand for (display only; Raw shows the body as received)" }
    : { enabled: false, title: "Pretty view only — Raw shows the body exactly as received" };
}
