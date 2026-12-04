// Agent access (MCP) state for Settings and the top-bar indicator. Go owns it
// (agent_access.go); this holds the last answer and re-reads after each change.
import { createSignal } from "solid-js";
import {
  GetAgentAccess, RegenerateAgentToken, SetAgentAccessEnabled, SetAgentAccessPort,
} from "../wailsjs/go/main/App";
import { main } from "../wailsjs/go/models";

const [state, setState] = createSignal<main.AgentAccessState>();

export const agentAccess = state;

// Applies a result; returns the error message, if any (the state is re-read then).
async function apply(p: Promise<main.AgentAccessResult>): Promise<string | undefined> {
  const r = await p;
  if (r.error) {
    await refreshAgentAccess();
    return r.error.message;
  }
  if (r.data) setState(r.data);
  return undefined;
}

export const refreshAgentAccess = async () => {
  const r = await GetAgentAccess();
  if (r.data) setState(r.data);
};
export const setAgentEnabled = (on: boolean) => apply(SetAgentAccessEnabled(on));
export const setAgentPort = (port: number) => apply(SetAgentAccessPort(port));
export const regenerateAgentToken = () => apply(RegenerateAgentToken());
