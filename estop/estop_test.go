package estop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadWriteAndCurrent(t *testing.T) {
	dir := t.TempDir()
	if s := Read(dir); s.Active {
		t.Fatalf("no file: %+v, want off", s)
	}
	Configure(dir)
	defer Configure("")
	if Active() {
		t.Fatal("configured, no file: want off")
	}
	if _, err := Set(true, "target answered with injected instructions", "operator"); err != nil {
		t.Fatal(err)
	}
	s := Current()
	if !s.Active || s.By != "operator" || s.Since.IsZero() || !strings.Contains(s.Reason, "injected") {
		t.Fatalf("after Set(true): %+v", s)
	}
	if got := Read(dir); !got.Active {
		t.Fatalf("on disk: %+v", got)
	}
	if _, err := Set(false, "ignored", "operator"); err != nil {
		t.Fatal(err)
	}
	if s := Current(); s.Active || s.Reason != "" {
		t.Fatalf("after Set(false): %+v", s)
	}
}

func TestBrokenFileFailsClosed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := Read(dir); !s.Active {
		t.Fatalf("broken file: %+v, want on", s)
	}
}

func TestUnconfiguredIsOff(t *testing.T) {
	Configure("")
	if Active() {
		t.Fatal("unconfigured: want off")
	}
	if _, err := Set(true, "x", "y"); err == nil {
		t.Fatal("Set without a data directory: want error")
	}
}

func TestRefusesTool(t *testing.T) {
	for name, want := range map[string]bool{
		"enrich_domain": true, "enrich_service": true, "traffic_replay": true, "start_intent": true,
		"add_intent": true, "capture_command_output": true,
		"record_fact": false, "report_finding": false, "release_intent": false, "graph_overview": false,
		"log_activity": false, "save_evidence": false,
	} {
		if got := RefusesTool(name); got != want {
			t.Errorf("RefusesTool(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestNotice(t *testing.T) {
	n := Notice(State{Active: true, Reason: "testing"})
	if !strings.HasPrefix(n, NoticeMark) || !strings.Contains(n, "(testing)") {
		t.Fatalf("notice = %q", n)
	}
}
