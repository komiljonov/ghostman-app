// Update UI rules (pure; updateModel.test.ts).

export type PopupPhase = "offer" | "downloading" | "installed" | "manual" | "error" | "cancelled";

// The popup's phase after "Update now" answered (Go's ApplyUpdate status).
export function popupPhase(status: string): PopupPhase {
  switch (status) {
    case "installed":
    case "manual":
    case "cancelled":
      return status;
    default:
      return "error";
  }
}

// Reopening the popup (profile menu, About's "Show"): after a failed, cancelled
// or manual attempt it offers the update again; a running download or an
// installed update keeps its phase.
export const reopenPhase = (p: PopupPhase): PopupPhase => (p === "downloading" || p === "installed" ? p : "offer");

// "12.4 of 30.1 MB" / "1.2 MB" (unknown total).
export function progressText(done: number, total: number): string {
  const mb = (n: number) => (n / (1024 * 1024)).toFixed(1);
  return total > 0 ? `${mb(done)} of ${mb(total)} MB` : `${mb(done)} MB`;
}

export const progressFraction = (done: number, total: number) => (total > 0 ? Math.min(1, done / total) : 0);

// The About section's line after "Check for updates".
export function checkLine(r: { status: string; message: string }): { text: string; tone: "ok" | "info" | "error" } {
  switch (r.status) {
    case "up_to_date":
      return { text: r.message || "Ghostman is up to date.", tone: "ok" };
    case "available":
    case "skipped":
      return { text: r.message, tone: "info" };
    case "unsupported":
    case "dev":
      return { text: r.message, tone: "info" };
    default:
      return { text: r.message || "Could not check for updates.", tone: "error" };
  }
}

// "4 Dec 2026" from the server's RFC 3339 time ("" when absent).
export function releaseDate(iso: string): string {
  const t = Date.parse(iso);
  return Number.isNaN(t) ? "" : new Date(t).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" });
}

// Settings → About, next to the version (Windows only; Go: install.go): whether this copy came from the
// setup wizard or is the standalone exe. "" elsewhere → no label.
export function installLabel(kind: string | undefined): { text: string; title: string } | undefined {
  if (kind === "installed") {
    return { text: "Installed", title: "Installed with the setup wizard — uninstall it from Windows' Apps & features" };
  }
  if (kind === "portable") return { text: "Portable", title: "The standalone exe — not installed with the setup wizard" };
  return undefined;
}
