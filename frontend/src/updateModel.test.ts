import { describe, expect, it } from "vitest";
import { CHANGELOG, isTabKey, normalizeSaved, refFromKey, tabKey } from "./tabModel";
import { checkLine, installLabel, popupPhase, progressFraction, progressText, reopenPhase } from "./updateModel";

describe("update popup rules", () => {
  it("maps Go's apply status to the popup phase", () => {
    expect(popupPhase("installed")).toBe("installed");
    expect(popupPhase("manual")).toBe("manual");
    expect(popupPhase("cancelled")).toBe("cancelled");
    expect(popupPhase("error")).toBe("error");
    expect(popupPhase("anything else")).toBe("error");
  });
  it("reopening offers the update again unless it is downloading or installed", () => {
    expect(reopenPhase("error")).toBe("offer");
    expect(reopenPhase("cancelled")).toBe("offer");
    expect(reopenPhase("manual")).toBe("offer");
    expect(reopenPhase("offer")).toBe("offer");
    expect(reopenPhase("downloading")).toBe("downloading");
    expect(reopenPhase("installed")).toBe("installed");
  });
  it("progress", () => {
    expect(progressText(5 * 1048576, 20 * 1048576)).toBe("5.0 of 20.0 MB");
    expect(progressText(1048576, 0)).toBe("1.0 MB");
    expect(progressFraction(5, 20)).toBe(0.25);
    expect(progressFraction(5, 0)).toBe(0);
  });
  it("the About check line", () => {
    expect(checkLine({ status: "up_to_date", message: "" })).toEqual({ text: "Ghostman is up to date.", tone: "ok" });
    expect(checkLine({ status: "skipped", message: "Ghostman 1.1.0 is available (you skipped it)." }).tone).toBe("info");
    expect(checkLine({ status: "error", message: "could not reach the update server" }).tone).toBe("error");
  });
});

describe("the changelog tab kind", () => {
  it("is a singleton tab that persists like History", () => {
    expect(tabKey(CHANGELOG)).toBe("changelog:");
    expect(isTabKey("changelog:")).toBe(true);
    expect(refFromKey("changelog:")).toEqual(CHANGELOG);
    expect(normalizeSaved({ open: [{ kind: "changelog", id: "x" }, { kind: "changelog", id: "" }] }).open).toEqual([CHANGELOG]);
  });
});

describe("install label", () => {
  it("names installed and portable copies, nothing elsewhere", () => {
    expect(installLabel("installed")?.text).toBe("Installed");
    expect(installLabel("portable")?.text).toBe("Portable");
    expect(installLabel("")).toBeUndefined();
    expect(installLabel(undefined)).toBeUndefined();
  });
});
