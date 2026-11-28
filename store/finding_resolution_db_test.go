package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

func lockRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "dismissed", "merged"})
}

func TestResolveFindingsMock(t *testing.T) {
	t.Parallel()

	t.Run("success sorts and dedupes ids", func(t *testing.T) {
		s, mock := newRegexpMockStore(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT f\.id, f\.dismissed.*JOIN tasks t.*t\.exploration_id = \$1 AND f\.id = ANY\(\$2\).*FOR UPDATE OF f`).
			WithArgs(int64(10), []int64{1, 2}).
			WillReturnRows(lockRows().AddRow(int64(1), false, false).AddRow(int64(2), false, false))
		mock.ExpectExec(`UPDATE findings SET status = \$1, resolved_at = now\(\), resolution_note = \$2`).
			WithArgs(tools.FindingStatusRemediated, "retest clean", []int64{1, 2}).
			WillReturnResult(sqlmock.NewResult(0, 2))
		mock.ExpectCommit()

		n, err := s.ResolveFindings(context.Background(), 10, []int64{2, 1, 2}, tools.FindingStatusRemediated, "  retest clean ")
		if err != nil {
			t.Fatalf("ResolveFindings: %v", err)
		}
		if n != 2 {
			t.Errorf("updated = %d, want 2", n)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("unmet expectations: %v", err)
		}
	})

	t.Run("finding of another engagement", func(t *testing.T) {
		s, mock := newRegexpMockStore(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT f\.id, f\.dismissed`).
			WithArgs(int64(10), []int64{1, 99}).
			WillReturnRows(lockRows().AddRow(int64(1), false, false))
		mock.ExpectRollback()

		_, err := s.ResolveFindings(context.Background(), 10, []int64{1, 99}, tools.FindingStatusAcceptedRisk, "owner ok")
		if !errors.Is(err, tools.ErrFindingNotInEngagement) {
			t.Fatalf("err = %v, want ErrFindingNotInEngagement", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("unmet expectations: %v", err)
		}
	})

	t.Run("dismissed finding", func(t *testing.T) {
		s, mock := newRegexpMockStore(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT f\.id, f\.dismissed`).
			WithArgs(int64(10), []int64{3}).
			WillReturnRows(lockRows().AddRow(int64(3), true, false))
		mock.ExpectRollback()

		_, err := s.ResolveFindings(context.Background(), 10, []int64{3}, tools.FindingStatusRemediated, "x")
		if !errors.Is(err, tools.ErrFindingNotResolvable) {
			t.Fatalf("err = %v, want ErrFindingNotResolvable", err)
		}
	})

	t.Run("invalid status", func(t *testing.T) {
		s, mock := newRegexpMockStore(t)
		for _, status := range []string{"dismissed", "false_positive", "confirmed", ""} {
			if _, err := s.ResolveFindings(context.Background(), 10, []int64{1}, status, "x"); !errors.Is(err, tools.ErrInvalidResolutionStatus) {
				t.Errorf("status %q: err = %v, want ErrInvalidResolutionStatus", status, err)
			}
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("no query expected: %v", err)
		}
	})

	t.Run("no ids", func(t *testing.T) {
		s, _ := newRegexpMockStore(t)
		if _, err := s.ResolveFindings(context.Background(), 10, nil, tools.FindingStatusRemediated, "x"); err == nil {
			t.Fatal("expected error for empty ids")
		}
	})
}

func TestReopenFindingsMock(t *testing.T) {
	t.Parallel()

	t.Run("reopens resolved findings to confirmed", func(t *testing.T) {
		s, mock := newRegexpMockStore(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT f\.id, f\.dismissed`).
			WithArgs(int64(10), []int64{4}).
			WillReturnRows(lockRows().AddRow(int64(4), false, false))
		mock.ExpectExec(`UPDATE findings SET status = \$1, resolved_at = NULL.*resolution_note \|\| E'\\n' \|\| \$2.*status IN \(\$4, \$5\)`).
			WithArgs(FindingStatusConfirmed, sqlmock.AnyArg(), []int64{4}, tools.FindingStatusRemediated, tools.FindingStatusAcceptedRisk).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		changed, err := s.ReopenFinding(context.Background(), 10, 4, "issue back on retest")
		if err != nil {
			t.Fatalf("ReopenFinding: %v", err)
		}
		if !changed {
			t.Error("changed = false, want true")
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("unmet expectations: %v", err)
		}
	})

	t.Run("dismissed findings may be named but are not reopened", func(t *testing.T) {
		s, mock := newRegexpMockStore(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT f\.id, f\.dismissed`).
			WithArgs(int64(10), []int64{5}).
			WillReturnRows(lockRows().AddRow(int64(5), true, false))
		mock.ExpectExec(`UPDATE findings SET status = \$1, resolved_at = NULL`).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		n, err := s.ReopenFindings(context.Background(), 10, []int64{5}, "")
		if err != nil || n != 0 {
			t.Fatalf("ReopenFindings = %d, %v; want 0, nil", n, err)
		}
	})

	t.Run("other engagement", func(t *testing.T) {
		s, mock := newRegexpMockStore(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT f\.id, f\.dismissed`).
			WithArgs(int64(10), []int64{7}).
			WillReturnRows(lockRows())
		mock.ExpectRollback()

		if _, err := s.ReopenFindings(context.Background(), 10, []int64{7}, "x"); !errors.Is(err, tools.ErrFindingNotInEngagement) {
			t.Fatalf("err = %v, want ErrFindingNotInEngagement", err)
		}
	})
}

func TestReopenNoteLine(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 4, 23, 0, 0, 0, time.FixedZone("x", -3*3600))
	if got := reopenNoteLine(now, " back again "); got != "Reopened 2026-03-05: back again" {
		t.Errorf("reopenNoteLine = %q", got)
	}
	if got := reopenNoteLine(now, ""); got != "Reopened 2026-03-05" {
		t.Errorf("reopenNoteLine empty = %q", got)
	}
}

func TestFindingResolutionExportRoundTrip(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 5, 1, 12, 30, 0, 0, time.UTC)
	m := map[string]any{}
	exportFindingResolution(m, sql.NullTime{Time: at, Valid: true}, "patched in v2")
	if m["resolution_note"] != "patched in v2" {
		t.Errorf("resolution_note = %v", m["resolution_note"])
	}
	got, ok := importResolvedAt(m).(time.Time)
	if !ok || !got.Equal(at) {
		t.Errorf("importResolvedAt = %v, want %v", importResolvedAt(m), at)
	}

	empty := map[string]any{}
	exportFindingResolution(empty, sql.NullTime{}, "")
	if len(empty) != 0 {
		t.Errorf("unresolved finding exported resolution keys: %v", empty)
	}
	if importResolvedAt(empty) != nil || importResolvedAt(map[string]any{"resolved_at": "garbage"}) != nil {
		t.Error("importResolvedAt should be nil for missing or bad values")
	}
}

func TestListFindingsIncludesResolutionMock(t *testing.T) {
	t.Parallel()
	s, mock := newRegexpMockStore(t)
	at := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	mock.ExpectQuery(`SELECT f\.id.*f\.resolved_at, f\.resolution_note.*FROM findings f`).
		WithArgs(int64(10)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "node_id", "vulnclass", "severity", "summary", "status", "merged_into", "dismissed", "dismiss_reason", "superseded_by_reopen", "resolved_at", "resolution_note"}).
			AddRow(int64(1), nil, "xss", "high", "s", tools.FindingStatusRemediated, nil, false, "", int64(0), at, "retested"))

	fs, err := s.ListFindings(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(fs) != 1 || fs[0].ResolvedAt == nil || !fs[0].ResolvedAt.Equal(at) || fs[0].ResolutionNote != "retested" {
		t.Errorf("finding = %+v", fs)
	}
}

// TestFindingResolutionDB runs against a real Postgres (ARTEX_TEST_PG).
func TestFindingResolutionDB(t *testing.T) {
	t.Parallel()
	s := testDB(t)
	ctx := context.Background()
	taskID, expID := testEngagement(t, s, "finding-resolution")
	_, otherExp := testEngagement(t, s, "finding-resolution-other")

	add := func(name string) int64 {
		id, _, err := s.AddFinding(ctx, tools.FindingInput{
			TaskID: taskID, ExplorationID: expID, VulnClass: "xss", Name: name,
			Severity: SeverityHigh, Summary: name,
		})
		if err != nil {
			t.Fatalf("AddFinding: %v", err)
		}
		return id
	}
	a, b, c := add("a"), add("b"), add("c")
	if err := s.DismissFinding(ctx, c, "false positive"); err != nil {
		t.Fatalf("DismissFinding: %v", err)
	}

	if _, err := s.ResolveFindings(ctx, otherExp, []int64{a}, tools.FindingStatusRemediated, "x"); !errors.Is(err, tools.ErrFindingNotInEngagement) {
		t.Fatalf("other engagement: err = %v", err)
	}
	if _, err := s.ResolveFindings(ctx, expID, []int64{a, c}, tools.FindingStatusRemediated, "x"); !errors.Is(err, tools.ErrFindingNotResolvable) {
		t.Fatalf("dismissed: err = %v", err)
	}
	n, err := s.ResolveFindings(ctx, expID, []int64{a, b}, tools.FindingStatusRemediated, "retest clean")
	if err != nil || n != 2 {
		t.Fatalf("ResolveFindings = %d, %v", n, err)
	}
	if err := s.ResolveFinding(ctx, expID, b, tools.FindingStatusAcceptedRisk, "owner accepts"); err != nil {
		t.Fatalf("ResolveFinding: %v", err)
	}

	byID := map[int64]tools.Finding{}
	list, err := s.ListFindings(ctx, expID)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	for _, f := range list {
		byID[f.ID] = f
	}
	if f := byID[a]; f.Status != tools.FindingStatusRemediated || f.ResolvedAt == nil || f.ResolutionNote != "retest clean" || f.Dismissed {
		t.Errorf("a = %+v", f)
	}
	if f := byID[b]; f.Status != tools.FindingStatusAcceptedRisk || f.ResolutionNote != "owner accepts" {
		t.Errorf("b = %+v", f)
	}

	rep, err := s.ListFindingsForReport(ctx, expID)
	if err != nil {
		t.Fatalf("ListFindingsForReport: %v", err)
	}
	if len(rep) != 2 {
		t.Errorf("report findings = %d, want 2 (resolved stay, dismissed go)", len(rep))
	}

	changed, err := s.ReopenFinding(ctx, expID, a, "issue back")
	if err != nil || !changed {
		t.Fatalf("ReopenFinding = %v, %v", changed, err)
	}
	if changed, _ := s.ReopenFinding(ctx, expID, a, "again"); changed {
		t.Error("reopening an open finding should change nothing")
	}
	list, _ = s.ListFindings(ctx, expID)
	for _, f := range list {
		if f.ID == a {
			if f.Status != FindingStatusConfirmed || f.ResolvedAt != nil || !strings.HasPrefix(f.ResolutionNote, "retest clean\nReopened ") || !strings.HasSuffix(f.ResolutionNote, ": issue back") {
				t.Errorf("reopened a = %+v", f)
			}
		}
	}

	exp, err := s.ExportEngagementData(ctx, taskID)
	if err != nil {
		t.Fatalf("ExportEngagementData: %v", err)
	}
	found := false
	for _, f := range exp.Findings {
		if exportMapInt64(f, "id") == b {
			found = true
			if f["status"] != tools.FindingStatusAcceptedRisk || f["resolution_note"] != "owner accepts" || f["resolved_at"] == nil {
				t.Errorf("exported b = %v", f)
			}
		}
	}
	if !found {
		t.Error("resolved finding missing from export")
	}
}
