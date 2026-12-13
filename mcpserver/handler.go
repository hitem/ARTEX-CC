package mcpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/estop"
	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
	"github.com/SREsAreHumanToo/ARTEX-CC/traffic"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func convertTool(t tools.Tool) mcp.Tool {
	schema, _ := json.Marshal(t.Schema)
	tool := mcp.NewToolWithRawSchema(t.Name, t.Description, schema)
	tool.Annotations.ReadOnlyHint = mcp.ToBoolPtr(t.ReadOnly)
	return tool
}

// stdioSessionID stands in for mcp-go's constant "stdio" session ID so that
// separate stdio server processes sharing one database hold distinct claims.
var stdioSessionID = "stdio-" + randomID()[:8]

func sessionKey(cs server.ClientSession) string {
	if id := cs.SessionID(); id != "stdio" {
		return id
	}
	return stdioSessionID
}

func callerSessionID(ctx context.Context) string {
	if cs := server.ClientSessionFromContext(ctx); cs != nil {
		return sessionKey(cs)
	}
	return ""
}

// makeHandlerWithNotifier runs t and, while the engagement is wrapping up,
// appends the wrap-up notice to every result, errors included, as a second
// text block. It repeats on every call because subagents share the session.
func makeHandlerWithNotifier(t tools.Tool, notifier ToolNotifier, wrapup *wrapupCache) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if st := estop.Current(); st.Active {
			if estop.RefusesTool(t.Name) {
				slog.Warn("tool refused: emergency stop is on", "tool", t.Name)
				return mcp.NewToolResultError(t.Name + " refused: " + estop.Notice(st)), nil
			}
			res := runTool(ctx, t, notifier, req)
			if n := injectionNoticeFor(callerSessionID(ctx)); n != "" {
				res.Content = append(res.Content, mcp.NewTextContent(n))
			}
			res.Content = append(res.Content, mcp.NewTextContent(estop.Notice(st)))
			return res, nil
		}
		res := runTool(ctx, t, notifier, req)
		if n := injectionNoticeFor(callerSessionID(ctx)); n != "" { // fork: traffic/injection.go
			res.Content = append(res.Content, mcp.NewTextContent(n))
		}
		if changesWrapup(t.Name) {
			wrapup.invalidate()
		}
		if level := wrapup.current(ctx); level != tools.WrapupNone {
			res.Content = append(res.Content, mcp.NewTextContent(tools.WrapupNotice(level)))
		}
		return res, nil
	}
}

func runTool(ctx context.Context, t tools.Tool, notifier ToolNotifier, req mcp.CallToolRequest) *mcp.CallToolResult {
	slog.Info("tool called", "tool", t.Name)
	ctx = tools.WithSessionID(ctx, callerSessionID(ctx))
	raw, err := json.Marshal(req.GetRawArguments())
	if err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error())
	}

	result, err := t.Run(ctx, json.RawMessage(raw))
	if err != nil {
		return mcp.NewToolResultError(err.Error())
	}
	if result.IsError {
		return mcp.NewToolResultError(result.Content)
	}
	if notifier != nil && !t.ReadOnly {
		notifier(t.Name, raw)
	}
	return mcp.NewToolResultText(result.Content)
}

// injectionSeen is, per MCP session, the newest injection flag it was warned about (fork addition,
// traffic/injection.go). A session that appears for the first time hears about flags from the
// last injectionLookback only.
var injectionSeen sync.Map // session key -> int64

const injectionLookback = 15 * time.Minute

func injectionNoticeFor(session string) string {
	var since int64
	if v, ok := injectionSeen.Load(session); ok {
		since = v.(int64)
	} else {
		all, _ := traffic.InjectionFlagsSince(0)
		cutoff := time.Now().Add(-injectionLookback)
		for _, f := range all {
			if f.At.Before(cutoff) {
				since = f.Seq
			}
		}
	}
	flags, last := traffic.InjectionFlagsSince(since)
	injectionSeen.Store(session, last)
	return traffic.InjectionNotice(flags)
}
