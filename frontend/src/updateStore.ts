// In-app updates, UI side: the popup's state and the About section's data. Go
// does everything (internal/updater, updates.go: check, download, verify,
// install, relaunch); this only shows it.
import { createSignal } from "solid-js";
import {
  ApplyUpdate, CancelUpdate, CheckForUpdates, GetUpdateInfo, RestartToUpdate, SetUpdateAutoCheck, SkipUpdateVersion,
} from "../wailsjs/go/main/App";
import type { main } from "../wailsjs/go/models";
import { BrowserOpenURL, EventsOn } from "../wailsjs/runtime/runtime";
import { popupPhase, reopenPhase, type PopupPhase } from "./updateModel";

const [info, setInfo] = createSignal<main.UpdateInfo>();
const [available, setAvailable] = createSignal<main.ReleaseView>();
const [popupOpen, setPopupOpen] = createSignal(false);
const [phase, setPhase] = createSignal<PopupPhase>("offer");
const [progress, setProgress] = createSignal<{ done: number; total: number }>({ done: 0, total: 0 });
const [message, setMessage] = createSignal<string>();
const [manualURL, setManualURL] = createSignal<string>();

export { info as updateInfo, available as updateAvailable, popupOpen as updatePopupOpen, phase as updatePhase, progress as updateProgress };
export { message as updateMessage, manualURL as updateManualURL };

let started = false;

// Startup: the current state, then Go's events (a background check found one;
// download progress).
export async function initUpdates() {
  if (started || typeof window === "undefined") return;
  started = true;
  EventsOn("update:available", (r: main.ReleaseView) => {
    setAvailable(r);
    setPhase("offer");
    setPopupOpen(true);
  });
  EventsOn("update:progress", (p: { done: number; total: number }) => setProgress(p));
  await refreshUpdateInfo();
  // The startup check may have finished before this subscribed: offer it now.
  if (info()?.available && info()?.state === "idle") setPopupOpen(true);
}

export async function refreshUpdateInfo() {
  const i = await GetUpdateInfo();
  setInfo(i);
  if (i.available) setAvailable(i.available);
  else if (i.state === "idle") setAvailable(undefined);
}

export function showUpdatePopup() {
  if (!available()) return;
  setPhase(reopenPhase(phase()));
  setPopupOpen(true);
}
export const hideUpdatePopup = () => setPopupOpen(false); // "Later": the profile menu keeps offering it

export async function updateNow() {
  setPhase("downloading");
  setProgress({ done: 0, total: available()?.size ?? 0 });
  setMessage(undefined);
  const r = await ApplyUpdate();
  setPhase(popupPhase(r.status));
  setMessage(r.message);
  setManualURL(r.download_url || undefined);
  await refreshUpdateInfo();
}

export const cancelUpdate = () => void CancelUpdate();

export async function skipVersion() {
  const v = available()?.version;
  if (!v) return;
  await SkipUpdateVersion(v);
  setPopupOpen(false);
  setAvailable(undefined);
  await refreshUpdateInfo();
}

export const restartNow = () => void RestartToUpdate();

export async function checkNow(): Promise<main.UpdateCheckResult> {
  const r = await CheckForUpdates();
  await refreshUpdateInfo();
  if (r.release && r.status === "available") setAvailable(r.release);
  return r;
}

export async function setAutoCheck(on: boolean) {
  await SetUpdateAutoCheck(on);
  await refreshUpdateInfo();
}

// Links in release notes open in the system browser (never inside the app).
export function openLink(e: MouseEvent) {
  const a = (e.target as HTMLElement | null)?.closest("a");
  if (!a) return;
  e.preventDefault();
  const href = a.getAttribute("href") ?? "";
  if (/^https?:\/\//i.test(href)) BrowserOpenURL(href);
}

export const openURL = (url: string) => BrowserOpenURL(url);
