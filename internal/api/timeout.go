package api

import (
	"context"
	"net/http"
	"slices"
)

// The cascading request timeout of a request or folder (NodeTimeout.Mode),
// stored on the server; the global default is local (settings
// request_timeout_seconds). Resolution happens in the UI
// (settingsResolver.resolveTimeout), like every cascading setting.
const (
	TimeoutModeInherit = "inherit" // the parent's setting, up to the global default
	TimeoutModeGlobal  = "global"  // the global default, skipping ancestors
	TimeoutModeCustom  = "custom"  // TimeoutMs

	// The server's range for timeout_ms (1 s to 10 min).
	TimeoutMinMs = 1000
	TimeoutMaxMs = 600000
)

// TimeoutModes lists the modes in display order.
var TimeoutModes = []string{TimeoutModeInherit, TimeoutModeGlobal, TimeoutModeCustom}

// ValidTimeoutMode reports whether m is a known mode.
func ValidTimeoutMode(m string) bool { return slices.Contains(TimeoutModes, m) }

// NodeTimeout is a node's stored timeout setting, unresolved.
type NodeTimeout struct {
	Mode      string `json:"mode"`
	TimeoutMs *int64 `json:"timeout_ms"`
}

// NormalizeNodeTimeout fills a missing mode (an older server) with inherit and
// drops a value that does not go with the mode.
func NormalizeNodeTimeout(t NodeTimeout) NodeTimeout {
	if !ValidTimeoutMode(t.Mode) {
		t.Mode = TimeoutModeInherit
	}
	if t.Mode != TimeoutModeCustom {
		t.TimeoutMs = nil
	}
	return t
}

// ValidNodeTimeout: a known mode; custom needs a value in the server's range.
func ValidNodeTimeout(t NodeTimeout) bool {
	if !ValidTimeoutMode(t.Mode) {
		return false
	}
	if t.Mode != TimeoutModeCustom {
		return true
	}
	return t.TimeoutMs != nil && *t.TimeoutMs >= TimeoutMinMs && *t.TimeoutMs <= TimeoutMaxMs
}

// SameNodeTimeout compares two normalized settings.
func SameNodeTimeout(a, b NodeTimeout) bool {
	a, b = NormalizeNodeTimeout(a), NormalizeNodeTimeout(b)
	if a.Mode != b.Mode {
		return false
	}
	return a.TimeoutMs == nil && b.TimeoutMs == nil || a.TimeoutMs != nil && b.TimeoutMs != nil && *a.TimeoutMs == *b.TimeoutMs
}

// nodeTimeoutWire is the PATCH shape: timeout_ms only with mode "custom" (the
// server refuses it with the others).
func nodeTimeoutWire(t NodeTimeout) map[string]any {
	if t.Mode == TimeoutModeCustom {
		return map[string]any{"mode": t.Mode, "timeout_ms": t.TimeoutMs}
	}
	return map[string]any{"mode": t.Mode}
}

// SetRequestTimeout sets a request's cascading timeout setting.
func (c *APIClient) SetRequestTimeout(ctx context.Context, id string, t NodeTimeout) (Request, error) {
	var out Request
	err := c.do(ctx, http.MethodPatch, requestPath(id), map[string]any{"timeout": nodeTimeoutWire(t)}, &out)
	return out.withDefaults(), err
}

// WithTimeout sets the folder patch's timeout object.
func (p FolderSettingsPatch) WithTimeout(t NodeTimeout) FolderSettingsPatch {
	p.Timeout = nodeTimeoutWire(t)
	return p
}
