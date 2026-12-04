import { describe, expect, it } from "vitest";
import { claudeCommand, indicatorTitle, maskedCommand, maskToken, parsePort, statusLine } from "./agentAccess";
import { closedNotice, planAgentChange } from "./agentChanges";
import { agentTag } from "./historyModel";

describe("agent access settings", () => {
  it("validates the port", () => {
    expect(parsePort("7411")).toEqual({ port: 7411 });
    expect(parsePort(" 1024 ")).toEqual({ port: 1024 });
    expect(parsePort("65535")).toEqual({ port: 65535 });
    expect(parsePort("1023")).toEqual({ error: "the port must be between 1024 and 65535" });
    expect(parsePort("65536")).toEqual({ error: "the port must be between 1024 and 65535" });
    expect(parsePort("80.5")).toEqual({ error: "the port must be a whole number" });
    expect(parsePort("")).toEqual({ error: "the port must be a whole number" });
    expect(parsePort("-1")).toEqual({ error: "the port must be a whole number" });
  });

  it("builds the Claude Code command", () => {
    expect(claudeCommand(7411, "abc123")).toBe(
      `claude mcp add --transport http ghostman http://127.0.0.1:7411/mcp --header "Authorization: Bearer abc123"`);
    expect(maskToken("0123456789abcdef")).toBe("••••••••••••cdef");
    expect(maskToken("")).toBe("");
    expect(maskedCommand(9000, "0123456789abcdef")).not.toContain("0123456789ab");
    expect(maskedCommand(9000, "0123456789abcdef")).toContain("127.0.0.1:9000/mcp");
  });

  it("says whether the server runs", () => {
    expect(statusLine({ enabled: true, port: 7411, running: true, error: "" })).toEqual({ text: "Running on 127.0.0.1:7411", tone: "ok" });
    expect(statusLine({ enabled: false, port: 7411, running: false, error: "" })).toEqual({ text: "Stopped", tone: "muted" });
    expect(statusLine({ enabled: true, port: 7411, running: false, error: "port 7411 is already in use — choose another port" }))
      .toEqual({ text: "Not running: port 7411 is already in use — choose another port", tone: "error" });
    expect(indicatorTitle(7411)).toContain("127.0.0.1:7411");
  });
});

describe("agent changes", () => {
  const tabs = [
    { key: "request:r1", kind: "request", id: "r1", name: "List users", unsaved: false },
    { key: "request:r2", kind: "request", id: "r2", name: "Create user", unsaved: true },
    { key: "request:r3", kind: "request", id: "r3", name: "Delete user", unsaved: false },
    { key: "env:e1", kind: "env", id: "e1", name: "dev", unsaved: false },
    { key: "history:", kind: "history", id: "", name: "History", unsaved: false },
  ];

  it("reloads clean tabs and keeps drafts", () => {
    const p = planAgentChange({ kinds: ["tree"], request_ids: ["r1", "r2"], deleted_ids: [] }, tabs);
    expect(p).toEqual({ refetch: true, history: false, reload: ["r1"], keepDraft: ["r2"], closed: [] });
  });

  it("closes tabs of deleted items with a notice", () => {
    const p = planAgentChange({ kinds: ["tree", "envs"], request_ids: [], deleted_ids: ["r3", "e1", "f9"] }, tabs);
    expect(p.closed).toEqual(["Delete user", "dev"]);
    expect(closedNotice(p.closed)).toBe("2 open items were deleted by an agent — their tabs were closed.");
    expect(closedNotice(["Delete user"])).toBe("“Delete user” was deleted by an agent — its tab was closed.");
    expect(closedNotice([])).toBeUndefined();
  });

  it("a send only refreshes history", () => {
    expect(planAgentChange({ kinds: ["history"], request_ids: [], deleted_ids: [] }, tabs))
      .toEqual({ refetch: false, history: true, reload: [], keepDraft: [], closed: [] });
  });
});

describe("history agent tag", () => {
  it("tags agent sends only", () => {
    expect(agentTag("agent")).toBe("agent");
    expect(agentTag("user")).toBeUndefined();
    expect(agentTag(undefined)).toBeUndefined();
  });
});
