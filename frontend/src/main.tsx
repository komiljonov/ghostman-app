import { render } from "solid-js/web";
import App from "./App";
import { initTheme } from "./themeStore";
import { initUIPrefs } from "./uiPrefs";
import { initRedirectDefault } from "./redirectDefault";
import { initTimeoutDefault } from "./timeoutDefault";
// Space Grotesk 600 (wordmark + large headings): bundled woff2, never loaded from the network.
import "@fontsource/space-grotesk/latin-600.css";
import "./tokens.css";
import "./style.css";

void initTheme(); // apply the saved theme before anything is visible for long
void initUIPrefs(); // sidebar width, response wrap
void initRedirectDefault(); // follow-redirects default (Settings)
void initTimeoutDefault(); // request timeout default (Settings)
render(() => <App />, document.getElementById("app")!);
