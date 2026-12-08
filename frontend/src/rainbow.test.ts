import { describe, expect, it } from "vitest";
import { brackets, pairAt, stepsOver } from "./rainbow";

const depths = (t: string) => brackets(t).map((b) => `${t[b.pos]}${b.depth}`).join(" ");

describe("rainbow brackets", () => {
  it("a pair shares its depth", () => {
    expect(depths(".data[] | map(select(.a))")).toBe("[0 ]0 (0 (1 )1 )0");
    expect(depths("{a: [(1)]}")).toBe("{0 [1 (2 )2 ]1 }0");
  });
  it("skips strings and comments, but not \\( … )", () => {
    expect(depths('.a == "(" | [1]')).toBe("[0 ]0");
    expect(depths('"\\"(" | (1)')).toBe("(0 )0");
    expect(depths('"x \\(.a[0]) ) y" | (1)')).toBe("(0 [1 ]1 )0 (0 )0");
    expect(depths("(1) # (")).toBe("(0 )0");
  });
  it("flags a closer that closes nothing; an open bracket keeps its color", () => {
    expect(depths("(1))")).toBe("(0 )0 )-1");
    expect(depths("(1]")).toBe("(0 ]-1");
    expect(depths("map(")).toBe("(0");
  });
  it("finds the pair at the cursor", () => {
    const b = brackets("a(b)c");
    expect(pairAt(b, 2)).toEqual([1, 3]);
    expect(pairAt(b, 1)).toEqual([1, 3]);
    expect(pairAt(b, 4)).toEqual([3, 1]);
    expect(pairAt(b, 0)).toBeNull();
    expect(pairAt(brackets("a("), 2)).toBeNull();
  });
  it("steps over a closer only when everything is already closed", () => {
    expect(stepsOver("select(.a)", 9, ")")).toBe(true);
    expect(stepsOver("map(select(.a)", 13, ")")).toBe(false); // one more is needed
    expect(stepsOver("select(.a)", 10, ")")).toBe(false);
    expect(stepsOver('select(.a == ")")', 14, ")")).toBe(false); // in a string
  });
});
