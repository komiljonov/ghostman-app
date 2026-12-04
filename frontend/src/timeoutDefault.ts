// The global request timeout (local, Settings, whole seconds) as a signal, so
// every "Use global" / inherit-to-the-top label re-resolves live when it changes.
import { createSignal } from "solid-js";
import { GetRequestTimeoutDefault, SetRequestTimeoutDefault } from "../wailsjs/go/main/App";
import type { session } from "../wailsjs/go/models";
import { TIMEOUT_DEFAULT_SECONDS } from "./timeoutSettings";

const [value, setValue] = createSignal(TIMEOUT_DEFAULT_SECONDS);

export const timeoutDefault = value;

export async function initTimeoutDefault() {
  try {
    setValue(await GetRequestTimeoutDefault());
  } catch {
    // bridge not ready: keep 30
  }
}

// Shown at once; restored when Go refuses it.
export async function setTimeoutDefault(next: number): Promise<session.Problem | undefined> {
  const from = value();
  if (from === next) return undefined;
  setValue(next);
  const result = await SetRequestTimeoutDefault(next);
  if (result.error) setValue(from);
  return result.error;
}
