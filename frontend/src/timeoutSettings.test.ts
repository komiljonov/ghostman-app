import { describe, expect, it } from "vitest";
import { resolveTimeout, TimeoutLevel } from "./settingsResolver";
import { buildTree } from "./tree";
import {
  choiceToSave, describeTimeout, effectiveTimeout, errorSource, formatSeconds, parseSeconds,
  shownTimeout, timeoutOptions, timeoutOverrides,
} from "./timeoutSettings";

const lvl = (id: string, mode: string, ms: number | null = null, kind: "request" | "folder" = "folder"): TimeoutLevel =>
  ({ id, kind, name: id, timeout: { mode, ms } });

describe("resolveTimeout matrix", () => {
  const req = (mode: string, ms: number | null = null) => lvl("req", mode, ms, "request");
  it.each([
    // [request, folders bottom-up, global seconds, → ms, label]
    ["own custom", req("custom", 2000), [lvl("slow", "custom", 60000)], 30, 2000, "2s (this request)"],
    ["global stops the chain", req("global"), [lvl("slow", "custom", 60000)], 3, 3000, "3s (global)"],
    ["inherit walks to a folder", req("inherit"), [lvl("slow-reports", "custom", 5000)], 30, 5000, "5s (from folder ‘slow-reports’)"],
    ["inherit walks past inherit folders", req("inherit"), [lvl("inner", "inherit"), lvl("outer", "custom", 90000)], 30, 90000, "90s (from folder ‘outer’)"],
    ["a folder on global stops there", req("inherit"), [lvl("inner", "global"), lvl("outer", "custom", 90000)], 10, 10000, "10s (global)"],
    ["chain end → global", req("inherit"), [lvl("api", "inherit")], 30, 30000, "30s (global)"],
    ["no folders → global", req("inherit"), [], 45, 45000, "45s (global)"],
    ["custom without a value is inherit", req("custom", null), [lvl("api", "custom", 7000)], 30, 7000, "7s (from folder ‘api’)"],
    ["custom out of range is inherit", req("custom", 999), [], 30, 30000, "30s (global)"],
    ["unknown modes are inherit", req("sideways"), [lvl("api", "custom", 4000)], 30, 4000, "4s (from folder ‘api’)"],
  ] as const)("%s", (_, node, ancestors, global, wantMs, wantLabel) => {
    const r = resolveTimeout(node, [...ancestors], global);
    expect(r.ms).toBe(wantMs);
    expect(describeTimeout(r)).toBe(wantLabel);
  });
});

describe("timeout labels and sources", () => {
  const tree = buildTree(
    [{ id: "f1", name: "slow", sort_order: 0, timeout: { mode: "custom", timeout_ms: 60000 } }, { id: "f2", parent_id: "f1", name: "v2", sort_order: 0 }],
    [
      { id: "r1", folder_id: "f2", name: "Report", method: "GET", url: "", sort_order: 0 },
      { id: "r2", name: "Root", method: "GET", url: "", sort_order: 0, timeout: { mode: "custom", timeout_ms: 2000 } },
    ],
  );
  it("inherit names the value and where it comes from; global names the default", () => {
    expect(timeoutOptions(tree, "r1", 30).map((o) => o.label)).toEqual([
      "Inherit from parent — currently: 60s (from folder ‘slow’)",
      "Use global setting — currently: 30s",
      "Custom",
    ]);
    expect(timeoutOptions(tree, "r2", 30)[0].label).toBe("Inherit from parent — currently: 30s (global)");
  });
  it("a global change re-resolves the labels", () => {
    expect(timeoutOptions(tree, "r2", 60)[0].label).toBe("Inherit from parent — currently: 60s (global)");
    expect(timeoutOptions(tree, "r2", 60)[1].label).toBe("Use global setting — currently: 60s");
  });
  it("effective timeout follows a draft value", () => {
    expect(effectiveTimeout(tree, "r2", 30).ms).toBe(2000);
    expect(effectiveTimeout(tree, "r2", 30, { mode: "inherit", ms: null }).ms).toBe(30000);
    expect(effectiveTimeout(tree, "missing", 12)).toEqual({ ms: 12000, source: { kind: "global" } });
  });
  it("error sources match Go's wording", () => {
    expect(errorSource(effectiveTimeout(tree, "r1", 30).source)).toBe("set on folder 'slow'");
    expect(errorSource(effectiveTimeout(tree, "r2", 30).source)).toBe("set on this request");
    expect(errorSource({ kind: "global" })).toBe("global default");
  });
  it("formats seconds", () => {
    expect(formatSeconds(5000)).toBe("5s");
    expect(formatSeconds(1500)).toBe("1.5s");
    expect(formatSeconds(600000)).toBe("600s");
  });
});

describe("timeout row values", () => {
  it("shows a custom without a valid value as inherit", () => {
    expect(shownTimeout({ mode: "custom", ms: 5000 })).toEqual({ mode: "custom", seconds: 5 });
    expect(shownTimeout({ mode: "custom", ms: null })).toEqual({ mode: "inherit", seconds: null });
    expect(shownTimeout({ mode: "global", ms: null })).toEqual({ mode: "global", seconds: null });
  });
  it("the override dot is anything but inherit", () => {
    expect(timeoutOverrides({ mode: "inherit", ms: null })).toBe(false);
    expect(timeoutOverrides({ mode: "global", ms: null })).toBe(true);
    expect(timeoutOverrides({ mode: "custom", ms: 1000 })).toBe(true);
  });
  it("choosing Custom keeps the current value until one is typed", () => {
    expect(choiceToSave("custom", null, 60000)).toEqual({ mode: "custom", ms: 60000 });
    expect(choiceToSave("custom", 2, 60000)).toEqual({ mode: "custom", ms: 2000 });
    expect(choiceToSave("global", 2, 60000)).toEqual({ mode: "global", ms: null });
  });
  it.each([
    ["1", 1], ["600", 600], [" 30 ", 30],
  ] as const)("accepts %j", (text, want) => expect(parseSeconds(text)).toEqual({ seconds: want }));
  it.each(["0", "601", "", "1.5", "-3", "abc"])("refuses %j", (text) => expect("error" in parseSeconds(text)).toBe(true));
});
