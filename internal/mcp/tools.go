package mcp

import (
	"context"
	"errors"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ToolError is a tool failure the agent reads: one plain sentence — what
// happened and what to do. It becomes a tool result with isError (never a
// transport error).
type ToolError struct{ Message string }

func (e *ToolError) Error() string { return e.Message }

// Fail builds a ToolError, turning the message into one sentence ending in a period.
func Fail(msg string) error {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = "the operation failed"
	}
	msg = strings.ToUpper(msg[:1]) + msg[1:]
	if !strings.HasSuffix(msg, ".") && !strings.HasSuffix(msg, "?") && !strings.HasSuffix(msg, "!") {
		msg += "."
	}
	return &ToolError{Message: msg}
}

// ToolFunc is a tool's body: the decoded input → a JSON-able result.
type ToolFunc[In any] func(ctx context.Context, in In) (any, error)

// Add registers a tool. A returned error that is not a ToolError is wrapped as
// one; a panic in the handler becomes a tool error too (never kills the server).
func Add[In any](s *sdk.Server, name, description string, h ToolFunc[In]) {
	sdk.AddTool(s, &sdk.Tool{Name: name, Description: description},
		func(ctx context.Context, _ *sdk.CallToolRequest, in In) (res *sdk.CallToolResult, out any, err error) {
			defer func() {
				if r := recover(); r != nil {
					res, out, err = nil, nil, Fail("the tool failed unexpectedly — try again; if it keeps failing, report it")
				}
			}()
			v, err := h(ctx, in)
			if err != nil {
				var te *ToolError
				if !errors.As(err, &te) {
					err = Fail(err.Error())
				}
				return nil, nil, err
			}
			return nil, v, nil
		})
}
