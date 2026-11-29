package main

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The upstream file lets a helper outside serve (the container's `egress`
// command) choose where the recording proxy sends captured requests, so target
// traffic is both recorded and sent out through the chosen exit:
//
//	tool -> recording proxy (recorded) -> exit proxy -> target
//
// The helper writes a proxy URL, or "direct", to <data>/traffic/upstream-proxy.
// serve checks the file every second, applies a change with SetUpstreamProxy and
// writes the applied value (or "error") to upstream-proxy.applied, so the helper
// can confirm the switch before any tool sends a request.
const (
	upstreamFileName     = "upstream-proxy"
	upstreamAckSuffix    = ".applied"
	upstreamPollInterval = time.Second
)

// watchUpstreamFile applies path to the recording proxy until ctx ends.
func watchUpstreamFile(ctx context.Context, set func(string) error, path string, every time.Duration) {
	last := "\x00" // never a real value, so the first pass always applies
	for {
		last = applyUpstreamFile(set, path, last)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// applyUpstreamFile reads path and, when its value differs from last, applies
// it and writes the acknowledgement. It returns the value now in effect (or the
// rejected value, so a bad file is reported once, not every second). A missing
// file means direct and writes no acknowledgement.
func applyUpstreamFile(set func(string) error, path, last string) string {
	b, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("cannot read the upstream proxy file; the recording proxy keeps its route", "path", path, "err", err)
		return last
	}
	want := strings.TrimSpace(string(b))
	if want == "direct" {
		want = ""
	}
	if want == last {
		return last
	}
	if err := set(want); err != nil {
		slog.Error("upstream proxy file rejected; the recording proxy keeps its previous route", "path", path, "err", err)
		if exists {
			writeUpstreamAck(path, "error")
		}
		return want
	}
	shown := "direct"
	if want != "" {
		shown = redactProxy(want)
	}
	slog.Info("recording proxy upstream set", "upstream", shown)
	if exists {
		ack := want
		if ack == "" {
			ack = "direct"
		}
		writeUpstreamAck(path, ack)
	}
	return want
}

// writeUpstreamAck replaces path+".applied" atomically, owner-only (the value
// may carry proxy credentials).
func writeUpstreamAck(path, value string) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".upstream-ack-*")
	if err == nil {
		_, err = tmp.WriteString(value + "\n")
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(tmp.Name(), path+upstreamAckSuffix)
		}
		if err != nil {
			os.Remove(tmp.Name())
		}
	}
	if err != nil {
		slog.Warn("cannot write the upstream proxy acknowledgement", "path", path+upstreamAckSuffix, "err", err)
	}
}

// redactProxy hides a password in a proxy URL for logging.
func redactProxy(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(unparsable)"
	}
	return u.Redacted()
}
