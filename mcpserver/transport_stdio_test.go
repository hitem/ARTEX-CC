package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
	"github.com/mark3labs/mcp-go/server"
)

func TestStdioOverloadReleasesClaims(t *testing.T) {
	t.Parallel()

	gate := make(chan struct{})
	reg := tools.NewRegistry()
	reg.Register(tools.Tool{
		Name:        "block",
		Description: "blocks until gate is closed",
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
		Run: func(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
			select {
			case <-gate:
			case <-ctx.Done():
			}
			return tools.Result{Content: "ok"}, nil
		},
	})

	st := &releaseRecorder{}
	srv := New(reg, WithEngagement(st, 0, 0))
	srv.stdioOpts = []server.StdioOption{
		server.WithWorkerPoolSize(1),
		server.WithQueueSize(1),
	}

	// Build the input: initialize, then enough tool calls to fill the
	// single-slot queue and single rejection slot, then one more to
	// trigger ErrStdioServerOverloaded.
	var buf strings.Builder
	buf.WriteString(stdioInitialize)
	for i := 2; i <= 10; i++ {
		fmt.Fprintf(&buf, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"block","arguments":{}}}`+"\n", i)
	}

	done := make(chan error, 1)
	go func() { done <- srv.serveStdio(context.Background(), strings.NewReader(buf.String()), io.Discard) }()

	select {
	case err := <-done:
		if !errors.Is(err, server.ErrStdioServerOverloaded) {
			t.Fatalf("serveStdio returned %v, want ErrStdioServerOverloaded", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serveStdio did not return")
	}

	close(gate)

	if got := st.holders(); !slices.Equal(got, []string{stdioSessionID}) {
		t.Errorf("released %v, want the stdio session", got)
	}
}
