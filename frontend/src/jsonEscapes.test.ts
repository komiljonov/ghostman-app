import { describe, expect, it } from "vitest";
import { decodeAvailability, decodeJsonEscapes, shownBody } from "./jsonEscapes";

// Builds JSON text with literal backslashes without fighting TS escaping: "~" stands for "\".
const j = (s: string) => s.replace(/~/g, "\\");

describe("decodeJsonEscapes", () => {
  it("decodes the Cyrillic seller name from a real response", () => {
    const body = j(`{\n  "name": "~u0422~u0435~u0441~u0442~u043e~u0432~u044b~u0439 ~u0441~u0435~u043b~u043b~u0435~u0440 RoboHub",\n  "id": 28\n}`);
    expect(decodeJsonEscapes(body)).toBe(`{\n  "name": "Тестовый селлер RoboHub",\n  "id": 28\n}`);
  });

  it("keeps the meaning: parsing gives the same value", () => {
    const cases = [
      j(`{"a":"~u00e9~u00E9","~u043a~u043b~u044e~u0447":1,"e":"~ud83d~ude00"}`),
      j(`["~u0022","~u005c","~\\u0041","~n~t","x~u0000y","~u200b~u00a0~u2028~u2029"]`),
      j(`{"lone":"~ud83d x ~ude00","pair":"~uD83D~uDE00","mixed":"a~u0431c"}`),
    ];
    for (const c of cases) expect(JSON.parse(decodeJsonEscapes(c))).toEqual(JSON.parse(c));
  });

  it("decodes letters, keys, both hex cases and surrogate pairs", () => {
    expect(decodeJsonEscapes(j(`{"~u043a":"~u00e9~u00E9 ~ud83d~ude00"}`))).toBe(`{"к":"éé 😀"}`);
    expect(decodeJsonEscapes(j(`"~u0020"`))).toBe(`" "`);
  });

  it("keeps what would change the string or hide in it escaped", () => {
    for (const keep of ["~u0022", "~u005c", "~u0000", "~u001f", "~u007f", "~u0085", "~u00a0", "~u200b", "~u2028", "~u2029", "~ufeff", "~ue000"]) {
      expect(decodeJsonEscapes(j(`"${keep}"`))).toBe(j(`"${keep}"`));
    }
  });

  it("leaves lone surrogates, malformed escapes and escaped backslashes alone", () => {
    expect(decodeJsonEscapes(j(`"~ud83d"`))).toBe(j(`"~ud83d"`));
    expect(decodeJsonEscapes(j(`"~ude00~u0041"`))).toBe(j(`"~ude00A"`));
    expect(decodeJsonEscapes(j(`"~ud83d~u0041"`))).toBe(j(`"~ud83dA"`));
    expect(decodeJsonEscapes(j(`"~u12G4 ~u12"`))).toBe(j(`"~u12G4 ~u12"`));
    // "\\u0041" is a backslash followed by the text u0041, not an escape.
    expect(decodeJsonEscapes(j(`"~~u0041"`))).toBe(j(`"~~u0041"`));
    expect(decodeJsonEscapes(j(`"~"~u0041"`))).toBe(j(`"~"A"`));
  });

  it("touches only string contents", () => {
    expect(decodeJsonEscapes(j(`~u0041 "~u0041" ~u0041`))).toBe(j(`~u0041 "A" ~u0041`));
    // A cut-off line (truncated preview) does not leave the next line "inside a string".
    expect(decodeJsonEscapes(j(`"abc~u0041\n~u0041 "~u0042"`))).toBe(j(`"abcA\n~u0041 "B"`));
  });

  it("returns the same string when there is nothing to decode", () => {
    const s = `{"a": "plain"}`;
    expect(decodeJsonEscapes(s)).toBe(s);
    expect(decodeJsonEscapes(j(`"~u0022"`))).toBe(j(`"~u0022"`));
  });
});

describe("where it applies", () => {
  it("only in Pretty with the preference on", () => {
    const s = j(`"~u0422"`);
    expect(shownBody(s, true, true)).toBe(`"Т"`);
    expect(shownBody(s, false, true)).toBe(s);
    expect(shownBody(s, true, false)).toBe(s);
  });

  it("the checkbox is disabled with a reason outside Pretty", () => {
    expect(decodeAvailability(true).enabled).toBe(true);
    expect(decodeAvailability(false)).toEqual({ enabled: false, title: "Pretty view only — Raw shows the body exactly as received" });
  });
});
