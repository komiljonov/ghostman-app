// Settings → Agent access (MCP): the rules of the section (agent_access.go runs
// the server; this only validates and formats). Unit tested in agentAccess.test.ts.

export const MCP_MIN_PORT = 1024;
export const MCP_MAX_PORT = 65535;
export const MCP_DEFAULT_PORT = 7411;

export function parsePort(text: string): { port: number } | { error: string } {
  const t = text.trim();
  if (!/^\d+$/.test(t)) return { error: "the port must be a whole number" };
  const port = Number(t);
  if (port < MCP_MIN_PORT || port > MCP_MAX_PORT) return { error: `the port must be between ${MCP_MIN_PORT} and ${MCP_MAX_PORT}` };
  return { port };
}

export const endpointURL = (port: number) => `http://127.0.0.1:${port}/mcp`;

// The copy-ready command that registers the server with Claude Code.
export const claudeCommand = (port: number, token: string) =>
  `claude mcp add --transport http ghostman ${endpointURL(port)} --header "Authorization: Bearer ${token}"`;

// The token as shown until Show: its last 4 characters.
export const maskToken = (token: string) => (token ? `${"•".repeat(12)}${token.slice(-4)}` : "");

// The command with the token masked (what is visible while the token is hidden).
export const maskedCommand = (port: number, token: string) => claudeCommand(port, maskToken(token));

export interface AgentState {
  enabled: boolean;
  port: number;
  running: boolean;
  error: string;
}

export function statusLine(s: AgentState): { text: string; tone: "ok" | "muted" | "error" } {
  if (s.running) return { text: `Running on 127.0.0.1:${s.port}`, tone: "ok" };
  if (s.enabled && s.error) return { text: `Not running: ${s.error}`, tone: "error" };
  return { text: "Stopped", tone: "muted" };
}

export const indicatorTitle = (port: number) => `Agent access is on — MCP server on 127.0.0.1:${port}. Click for settings.`;
