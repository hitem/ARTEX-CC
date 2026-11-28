package report

import (
	"fmt"
	"sort"
	"strings"
)

// Resolution statuses, mirrored from tools so report stays dependency free.
const (
	statusRemediated   = "remediated"
	statusAcceptedRisk = "accepted_risk"
)

func isResolved(f ReportFinding) bool {
	return f.Status == statusRemediated || f.Status == statusAcceptedRisk
}

// splitResolved separates open findings from remediated and accepted_risk
// ones, keeping the input order within each.
func splitResolved(fs []ReportFinding) (open, resolved []ReportFinding) {
	for _, f := range fs {
		if isResolved(f) {
			resolved = append(resolved, f)
		} else {
			open = append(open, f)
		}
	}
	return open, resolved
}

func resolvedLabel(status string) string {
	switch status {
	case statusRemediated:
		return "Remediated"
	case statusAcceptedRisk:
		return "Accepted risk"
	}
	return status
}

// writeResolvedSummary adds the open vs resolved counts to the summary.
func writeResolvedSummary(b *strings.Builder, open, resolved []ReportFinding) {
	remediated := 0
	for _, f := range resolved {
		if f.Status == statusRemediated {
			remediated++
		}
	}
	fmt.Fprintf(b, "- Open findings: **%d**, resolved: **%d** (remediated %d, accepted risk %d)\n",
		len(open), len(resolved), remediated, len(resolved)-remediated)
}

// writeResolvedFindings writes the "Resolved findings" section; nothing when
// no finding is resolved.
func writeResolvedFindings(b *strings.Builder, resolved []ReportFinding) {
	if len(resolved) == 0 {
		return
	}
	fs := append([]ReportFinding(nil), resolved...)
	sort.SliceStable(fs, func(i, j int) bool { return sevRank[fs[i].Severity] < sevRank[fs[j].Severity] })
	b.WriteString("## Resolved findings\n\n")
	b.WriteString("These findings were confirmed and later remediated (fixed and verified by retest) or accepted as a risk by the owner. They are not false positives.\n\n")
	b.WriteString("| # | Severity | Finding | Status | Resolved | Note |\n| --- | --- | --- | --- | --- | --- |\n")
	for i, f := range fs {
		resolvedAt := "-"
		if f.ResolvedAt != nil {
			resolvedAt = f.ResolvedAt.UTC().Format("2006-01-02")
		}
		fmt.Fprintf(b, "| %d | %s | %s | %s | %s | %s |\n", i+1,
			strings.ToUpper(nz(f.Severity, "info")),
			tableCell(nz(f.Name, nz(f.VulnClass, "Uncategorized"))),
			resolvedLabel(f.Status), resolvedAt, tableCell(nz(f.ResolutionNote, "-")))
	}
	b.WriteString("\n")
}

// tableCell keeps text on one Markdown table row.
func tableCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\r\n", "<br>")
	return strings.ReplaceAll(s, "\n", "<br>")
}
