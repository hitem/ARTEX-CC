package report

import (
	"strings"
	"testing"
	"time"
)

func TestMarkdownResolvedFindingsSection(t *testing.T) {
	at := time.Date(2026, 5, 2, 9, 0, 0, 0, time.UTC)
	out := Markdown(Input{
		Title:       "t",
		GeneratedAt: at,
		Findings: []ReportFinding{
			{ID: 1, Name: "Open XSS", Severity: "high", Status: "confirmed"},
			{ID: 2, Name: "Fixed SQLi", Severity: "critical", Status: "remediated", ResolvedAt: &at, ResolutionNote: "retest | clean\nv2"},
			{ID: 3, Name: "Weak TLS", Severity: "low", Status: "accepted_risk", ResolvedAt: &at, ResolutionNote: "owner accepts"},
		},
	})

	for _, want := range []string{
		"Confirmed findings: **1**",
		"Open findings: **1**, resolved: **2** (remediated 1, accepted risk 1)",
		"## Resolved findings",
		"| 1 | CRITICAL | Fixed SQLi | Remediated | 2026-05-02 | retest \\| clean<br>v2 |",
		"| 2 | LOW | Weak TLS | Accepted risk | 2026-05-02 | owner accepts |",
		"### 1. [HIGH] Open XSS",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\n%s", want, out)
		}
	}
	findings := out[strings.Index(out, "## Findings"):strings.Index(out, "## Resolved findings")]
	if strings.Contains(findings, "Fixed SQLi") || strings.Contains(findings, "Weak TLS") {
		t.Errorf("resolved findings listed among open findings:\n%s", findings)
	}
}

func TestMarkdownNoResolvedSection(t *testing.T) {
	out := Markdown(Input{Findings: []ReportFinding{{ID: 1, Name: "x", Severity: "low"}}})
	if strings.Contains(out, "## Resolved findings") {
		t.Error("resolved section written without resolved findings")
	}
	if !strings.Contains(out, "Open findings: **1**, resolved: **0**") {
		t.Errorf("summary missing open/resolved counts:\n%s", out)
	}
}

func TestSplitResolved(t *testing.T) {
	open, resolved := splitResolved([]ReportFinding{
		{ID: 1, Status: "pending"}, {ID: 2, Status: "remediated"}, {ID: 3, Status: ""}, {ID: 4, Status: "accepted_risk"},
	})
	if len(open) != 2 || open[0].ID != 1 || open[1].ID != 3 || len(resolved) != 2 || resolved[0].ID != 2 || resolved[1].ID != 4 {
		t.Errorf("open=%v resolved=%v", open, resolved)
	}
}
