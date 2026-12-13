package store

import (
	"context"
	"reflect"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// TestClassCoverageDB runs against a real Postgres (ARTEX_TEST_PG).
func TestClassCoverageDB(t *testing.T) {
	t.Parallel()
	s := testDB(t)
	ctx := context.Background()
	taskID, expID := testEngagement(t, s, "class-coverage")

	www, err := s.InsertAsset(ctx, taskID, tools.AssetInput{Type: AssetSubdomain, Domain: "www.class-coverage.example.com"})
	if err != nil {
		t.Fatalf("InsertAsset www: %v", err)
	}
	if _, err := s.InsertAsset(ctx, taskID, tools.AssetInput{Type: AssetService, URL: "https://www.class-coverage.example.com"}); err != nil {
		t.Fatalf("InsertAsset service: %v", err)
	}
	ip, err := s.InsertAsset(ctx, taskID, tools.AssetInput{Type: AssetIP, IP: "203.0.113.77"})
	if err != nil {
		t.Fatalf("InsertAsset ip: %v", err)
	}

	if _, err := s.AddFact(ctx, expID, 0, map[string]any{"summary": "Tested the login form, nothing found"}, []int64{www}); err != nil {
		t.Fatalf("AddFact: %v", err)
	}
	if _, _, err := s.AddFinding(ctx, tools.FindingInput{
		TaskID: taskID, ExplorationID: expID, VulnClass: "xss", Name: "Reflected XSS in q",
		Severity: SeverityMedium, Summary: "q is reflected unescaped", AssetIDs: []int64{www},
	}); err != nil {
		t.Fatalf("AddFinding: %v", err)
	}
	if err := s.RecordCoverage(ctx, taskID, tools.CoverageEntry{
		Surface: "https://www.class-coverage.example.com/api/orders", RiskArea: "idor",
		Outcome: OutcomeNoIssueFound, Evidence: "other user's order id returns 403",
	}); err != nil {
		t.Fatalf("RecordCoverage: %v", err)
	}

	cc, err := s.ClassCoverage(ctx, taskID, expID, 0)
	if err != nil {
		t.Fatalf("ClassCoverage: %v", err)
	}
	if cc.AssetsTotal != 3 {
		t.Fatalf("AssetsTotal = %d, want 3 (%+v)", cc.AssetsTotal, cc)
	}
	rows := map[int64]tools.AssetClassGaps{}
	for _, r := range cc.Assets {
		rows[r.AssetID] = r
	}
	if got := rows[www].Tested; !reflect.DeepEqual(got, []string{"auth", "authz", "xss"}) {
		t.Errorf("www tested = %v", got)
	}
	if got := rows[www].Missing; !reflect.DeepEqual(got, []string{"injection", "ssrf", "files", "logic", "exposure"}) {
		t.Errorf("www missing = %v", got)
	}
	if got := rows[ip].Missing; !reflect.DeepEqual(got, []string{"exposure", "service"}) {
		t.Errorf("ip missing = %v", got)
	}

	ov, err := s.GraphOverview(ctx, expID)
	if err != nil {
		t.Fatalf("GraphOverview: %v", err)
	}
	if ov.ClassGaps == nil || ov.ClassGaps.AssetsTotal != 3 {
		t.Errorf("overview class_gaps = %+v (coverage %v)", ov.ClassGaps, ov.Coverage)
	}
}
