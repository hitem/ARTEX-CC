package enrich

import (
	"strings"
	"testing"
)

func TestTargetUserAgent_Default(t *testing.T) {
	t.Setenv("ARTEX_TARGET_USER_AGENT", "")
	ua := TargetUserAgent()
	if ua != DefaultTargetUserAgent {
		t.Fatalf("want default UA, got %q", ua)
	}
	for _, bad := range []string{"artex", "enricher", "compatible;"} {
		if strings.Contains(strings.ToLower(ua), bad) {
			t.Errorf("default UA must not identify the tool (%q): %q", bad, ua)
		}
	}
}

func TestTargetUserAgent_Env(t *testing.T) {
	t.Setenv("ARTEX_TARGET_USER_AGENT", "  Custom/1.0  ")
	if ua := TargetUserAgent(); ua != "Custom/1.0" {
		t.Fatalf("want env UA, got %q", ua)
	}
	t.Setenv("ARTEX_TARGET_USER_AGENT", "bad\nvalue")
	if ua := TargetUserAgent(); ua != DefaultTargetUserAgent {
		t.Fatalf("control characters must fall back to default, got %q", ua)
	}
}
