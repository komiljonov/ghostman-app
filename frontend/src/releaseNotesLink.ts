// Opening the Release notes tab from outside MainScreen (Settings → About): the
// tabs exist only while logged in, so MainScreen registers the opener.
import { createSignal } from "solid-js";

const [opener, setOpener] = createSignal<(() => void) | undefined>();
export const openReleaseNotes = opener;
export const registerReleaseNotes = (fn: (() => void) | undefined) => setOpener(() => fn);
