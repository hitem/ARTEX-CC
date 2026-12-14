package api

import (
	"strings"
	"testing"
)

func TestFocusedRunInstructions(t *testing.T) {
	f := &findingBrief{ID: 31, TaskID: 2, Name: "Exposed admin panel", Severity: "high", Vulnclass: "exposure",
		Summary: "admin.example.com/admin answers without login", Evidence: strings.Repeat("e", 5000), Status: "confirmed", Assets: "https://admin.example.com"}
	r := retestInstructions([]*findingBrief{f})
	for _, want := range []string{"focused task", "Finding #31: Exposed admin panel", "https://admin.example.com", "add_finding_note", "resolve_finding", "control request", "[... cut"} {
		if !strings.Contains(r, want) {
			t.Errorf("retest instructions miss %q", want)
		}
	}
	if len(r) > maxInstructions {
		t.Errorf("retest instructions are %d bytes, over %d", len(r), maxInstructions)
	}
	many := make([]*findingBrief, maxRetestFindings)
	for i := range many {
		many[i] = f
	}
	if r := retestInstructions(many); len(r) > maxInstructions || !strings.Contains(r, "Finding #31") {
		t.Errorf("20-finding retest instructions are %d bytes (limit %d)", len(r), maxInstructions)
	}
	d := disproveInstructions([]*findingBrief{f})
	for _, want := range []string{"focused task", "Finding #31: Exposed admin panel", "DISPROVE", `kind "disprove"`, "Verdict: survives",
		"open proof gap", "not a refutation", "Do not resolve, reopen, dismiss", "[... cut", "/opt/runner/disprove-checks.md", "/work/.artex/patterns.md"} {
		if !strings.Contains(d, want) {
			t.Errorf("disprove instructions miss %q", want)
		}
	}
	if r := disproveInstructions(many); len(r) > maxInstructions || !strings.Contains(r, "Finding #31") || !strings.Contains(r, "DISPROVE") {
		t.Errorf("20-finding disprove instructions are %d bytes (limit %d)", len(r), maxInstructions)
	}
	a := askInstructions(f, "write a PoC with curl")
	for _, want := range []string{"The operator's request about finding #31 follows", "write a PoC with curl", `kind "answer"`, "Do not resolve"} {
		if !strings.Contains(a, want) {
			t.Errorf("ask instructions miss %q", want)
		}
	}
	if len(a) > maxInstructions {
		t.Errorf("ask instructions are %d bytes, over %d", len(a), maxInstructions)
	}
}
