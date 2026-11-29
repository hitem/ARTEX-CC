package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyUpstreamFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, upstreamFileName)
	var got []string
	set := func(v string) error {
		if strings.HasPrefix(v, "ftp://") {
			return errors.New("unsupported scheme")
		}
		got = append(got, v)
		return nil
	}
	ack := func() string {
		b, err := os.ReadFile(path + upstreamAckSuffix)
		if err != nil {
			return "<none>"
		}
		return strings.TrimSpace(string(b))
	}
	write := func(v string) {
		if err := os.WriteFile(path, []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Missing file: direct, no acknowledgement written.
	last := applyUpstreamFile(set, path, "\x00")
	if last != "" || len(got) != 1 || got[0] != "" || ack() != "<none>" {
		t.Fatalf("missing file: last=%q got=%q ack=%q", last, got, ack())
	}

	write("http://user:secret@exit.example.com:8204")
	last = applyUpstreamFile(set, path, last)
	if last != "http://user:secret@exit.example.com:8204" || ack() != last {
		t.Fatalf("exit: last=%q ack=%q", last, ack())
	}

	// Unchanged value: not applied again.
	n := len(got)
	last = applyUpstreamFile(set, path, last)
	if len(got) != n {
		t.Fatalf("unchanged value applied again: %q", got)
	}

	write("direct")
	last = applyUpstreamFile(set, path, last)
	if last != "" || got[len(got)-1] != "" || ack() != "direct" {
		t.Fatalf("direct: last=%q got=%q ack=%q", last, got, ack())
	}

	// Rejected value: acknowledged as error, route unchanged, reported once.
	write("ftp://exit.example.com:21")
	n = len(got)
	last = applyUpstreamFile(set, path, last)
	if ack() != "error" || len(got) != n {
		t.Fatalf("rejected: ack=%q got=%q", ack(), got)
	}
	if again := applyUpstreamFile(set, path, last); again != last || len(got) != n {
		t.Fatalf("rejected value retried: %q", got)
	}

	if info, err := os.Stat(path + upstreamAckSuffix); err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("ack file not owner-only: %v %v", info.Mode(), err)
	}
}

func TestRedactProxy(t *testing.T) {
	if r := redactProxy("http://user:secret@exit.example.com:8204"); strings.Contains(r, "secret") {
		t.Fatalf("password not redacted: %s", r)
	}
}
