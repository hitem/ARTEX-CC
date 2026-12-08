package mcpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"

	"github.com/mark3labs/mcp-go/server"
)

func (s *Server) ServeStdio(ctx context.Context) error {
	return s.serveStdio(ctx, os.Stdin, os.Stdout)
}

// serveStdio serves one client on in and out. Listen returns nil only when
// in reaches EOF, which means the client ended the session, so its claims
// are released. ErrStdioServerOverloaded is treated the same way: the
// session is gone, so its claims must not lapse on a timer. A canceled ctx
// (server shutdown) leaves claims to lapse.
func (s *Server) serveStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	stdio := server.NewStdioServer(s.mcp)
	stdio.SetErrorLogger(slog.NewLogLogger(slog.Default().Handler(), slog.LevelError))
	opts := s.stdioOpts
	if opts == nil {
		opts = []server.StdioOption{
			server.WithWorkerPoolSize(50),
			server.WithQueueSize(500),
		}
	}
	for _, opt := range opts {
		opt(stdio)
	}
	err := stdio.Listen(ctx, in, out)
	if err == nil || errors.Is(err, server.ErrStdioServerOverloaded) {
		if err != nil {
			slog.Error("stdio server overloaded, releasing claims before exit")
		}
		s.releaseEndedSession(stdioSessionID, nil)
	}
	return err
}
