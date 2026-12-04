package main

import (
	"context"
	"log/slog"
	"strconv"

	"ghostman/internal/mcp"
	"ghostman/internal/session"
)

// Agent access (MCP): a local MCP server inside the app (internal/mcp) so code
// agents can work in the open project (tools: agent_tools.go). Off by default;
// everything here is LOCAL settings — the token never reaches the Ghostman
// server and is never logged.

// Settings keys (local).
const (
	settingMCPEnabled = "mcp_enabled"
	settingMCPPort    = "mcp_port"
	settingMCPToken   = "mcp_token"
)

// AgentChangedEvent tells the UI an agent changed something; it re-fetches the
// affected views the way it does after its own mutations.
const AgentChangedEvent = "agent:changed"

// AgentChange is the event's payload.
type AgentChange struct {
	// Kinds: "tree", "envs", "proxies", "examples", "workspace", "history".
	Kinds []string `json:"kinds"`
	// RequestIDs are requests whose stored contents changed (open tabs reload them).
	RequestIDs []string `json:"request_ids"`
	// DeletedIDs are requests / folders / environments / proxies that are gone (their tabs close).
	DeletedIDs []string `json:"deleted_ids"`
}

// AgentAccessState is what Settings → Agent access shows.
type AgentAccessState struct {
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
	Token   string `json:"token"`   // "" until first enabled
	Running bool   `json:"running"` // listening now
	Error   string `json:"error"`   // why it is not running while enabled (port in use, ...)
}

type AgentAccessResult struct {
	Data  *AgentAccessState `json:"data"`
	Error *session.Problem  `json:"error,omitempty"`
}

func (a *App) initAgentAccess() {
	a.agent = mcp.New("ghostman", a.appVersion, a.registerAgentTools)
}

// startAgentAccess runs the server at app start when enabled.
func (a *App) startAgentAccess(ctx context.Context) {
	if a.store == nil || a.agent == nil {
		return
	}
	if a.agentSetting(ctx, settingMCPEnabled) == "1" {
		a.applyAgentAccess(ctx)
	}
}

func (a *App) stopAgentAccess() {
	if a.agent != nil {
		a.agent.Stop()
	}
}

func (a *App) agentSetting(ctx context.Context, key string) string {
	v, _, err := a.store.Setting(ctx, key)
	if err != nil {
		slog.Error("agent access: read setting", "key", key, "err", err)
	}
	return v
}

func (a *App) agentPort(ctx context.Context) int {
	if p, err := strconv.Atoi(a.agentSetting(ctx, settingMCPPort)); err == nil && mcp.ValidPort(p) {
		return p
	}
	return mcp.DefaultPort
}

// applyAgentAccess (re)starts or stops the server to match the settings.
func (a *App) applyAgentAccess(ctx context.Context) {
	if a.agentSetting(ctx, settingMCPEnabled) != "1" {
		a.agent.Stop()
		return
	}
	a.agent.Start(a.agentPort(ctx), a.agentSetting(ctx, settingMCPToken))
}

func (a *App) agentState(ctx context.Context) AgentAccessState {
	st := a.agent.Status()
	enabled := a.agentSetting(ctx, settingMCPEnabled) == "1"
	out := AgentAccessState{Enabled: enabled, Port: a.agentPort(ctx), Token: a.agentSetting(ctx, settingMCPToken), Running: st.Running}
	if enabled && !st.Running {
		out.Error = st.Error
	}
	return out
}

func (a *App) agentResult(err error) AgentAccessResult {
	if err != nil {
		return AgentAccessResult{Error: session.ProblemFrom(err)}
	}
	st := a.agentState(a.ctx)
	return AgentAccessResult{Data: &st}
}

// GetAgentAccess returns the settings and whether the server is running.
func (a *App) GetAgentAccess() AgentAccessResult {
	if a.store == nil || a.agent == nil {
		return AgentAccessResult{Data: &AgentAccessState{Port: mcp.DefaultPort}}
	}
	return a.agentResult(nil)
}

// SetAgentAccessEnabled turns the server on or off at once. The first enable
// generates the token.
func (a *App) SetAgentAccessEnabled(on bool) AgentAccessResult {
	ctx := a.ctx
	if on && a.agentSetting(ctx, settingMCPToken) == "" {
		tok, err := mcp.NewToken()
		if err != nil {
			return a.agentResult(err)
		}
		if err := a.store.PutSetting(ctx, settingMCPToken, tok); err != nil {
			return a.agentResult(err)
		}
	}
	v := "0"
	if on {
		v = "1"
	}
	if err := a.store.PutSetting(ctx, settingMCPEnabled, v); err != nil {
		return a.agentResult(err)
	}
	a.applyAgentAccess(ctx)
	return a.agentResult(nil)
}

// SetAgentAccessPort stores the port (1024–65535) and restarts a running server on it.
func (a *App) SetAgentAccessPort(port int) AgentAccessResult {
	if !mcp.ValidPort(port) {
		return AgentAccessResult{Error: &session.Problem{Kind: session.KindInvalid,
			Message: "the port must be a whole number between " + strconv.Itoa(mcp.MinPort) + " and " + strconv.Itoa(mcp.MaxPort)}}
	}
	if err := a.store.PutSetting(a.ctx, settingMCPPort, strconv.Itoa(port)); err != nil {
		return a.agentResult(err)
	}
	a.applyAgentAccess(a.ctx)
	return a.agentResult(nil)
}

// RegenerateAgentToken replaces the token; the old one stops working at once
// (a running server restarts with the new one).
func (a *App) RegenerateAgentToken() AgentAccessResult {
	tok, err := mcp.NewToken()
	if err != nil {
		return a.agentResult(err)
	}
	if err := a.store.PutSetting(a.ctx, settingMCPToken, tok); err != nil {
		return a.agentResult(err)
	}
	a.applyAgentAccess(a.ctx)
	return a.agentResult(nil)
}

// agentChanged tells the UI what an agent changed.
func (a *App) agentChanged(c AgentChange) {
	if c.Kinds == nil {
		c.Kinds = []string{}
	}
	if c.RequestIDs == nil {
		c.RequestIDs = []string{}
	}
	if c.DeletedIDs == nil {
		c.DeletedIDs = []string{}
	}
	if a.emit != nil {
		a.emit(a.ctx, AgentChangedEvent, c)
	}
}
