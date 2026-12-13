package store

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// TestActivityChainDB runs against a real Postgres (ARTEX_TEST_PG).
func TestActivityChainDB(t *testing.T) {
	t.Parallel()
	s := testDB(t)
	ctx := context.Background()
	_, expID := testEngagement(t, s, "activity-chain")

	// A legacy row from before the chain (no hash) is counted, not flagged.
	if _, err := s.ExecContext(ctx, `INSERT INTO activity (exploration_id, kind, summary) VALUES ($1, 'legacy', 'old')`, expID); err != nil {
		t.Fatal(err)
	}
	// Concurrent writers must still produce one linear chain.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := s.LogActivity(ctx, expID, tools.ActivityEntry{Worker: "w", Kind: "tool_call", Tool: "curl", Summary: "step"}); err != nil {
				t.Errorf("LogActivity %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	rep, err := s.VerifyActivityChain(ctx, expID, "")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK || rep.Rows != 9 || rep.Chained != 8 || rep.Legacy != 1 || rep.HeadHash == "" {
		t.Fatalf("clean chain: %+v", rep)
	}
	head := rep.HeadHash

	var mid int64
	if err := s.QueryRowContext(ctx, `SELECT id FROM activity WHERE exploration_id=$1 AND row_hash IS NOT NULL ORDER BY id OFFSET 3 LIMIT 1`, expID).Scan(&mid); err != nil {
		t.Fatal(err)
	}

	// Edit a row: its own hash fails.
	if _, err := s.ExecContext(ctx, `UPDATE activity SET summary='rewritten' WHERE id=$1`, mid); err != nil {
		t.Fatal(err)
	}
	rep, _ = s.VerifyActivityChain(ctx, expID, head)
	if rep.OK || rep.BrokenAt != mid || !strings.Contains(rep.Problem, "edited") {
		t.Fatalf("edited row: %+v", rep)
	}
	if _, err := s.ExecContext(ctx, `UPDATE activity SET summary='step' WHERE id=$1`, mid); err != nil {
		t.Fatal(err)
	}
	if rep, _ = s.VerifyActivityChain(ctx, expID, head); !rep.OK {
		t.Fatalf("restored row: %+v", rep)
	}

	// Delete a row: the next row's prev_hash no longer matches.
	if _, err := s.ExecContext(ctx, `DELETE FROM activity WHERE id=$1`, mid); err != nil {
		t.Fatal(err)
	}
	rep, _ = s.VerifyActivityChain(ctx, expID, "")
	if rep.OK || rep.BrokenAt <= mid || !strings.Contains(rep.Problem, "deleted") {
		t.Fatalf("deleted row: %+v", rep)
	}

	// A row written past ARTEX after the chain began.
	_, exp2 := testEngagement(t, s, "activity-chain-2")
	if _, err := s.LogActivity(ctx, exp2, tools.ActivityEntry{Kind: "k", Summary: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecContext(ctx, `INSERT INTO activity (exploration_id, kind, summary) VALUES ($1, 'forged', 'x')`, exp2); err != nil {
		t.Fatal(err)
	}
	if rep, _ = s.VerifyActivityChain(ctx, exp2, ""); rep.OK || !strings.Contains(rep.Problem, "past ARTEX") {
		t.Fatalf("forged row: %+v", rep)
	}

	// A head that is not in the chain (history rebuilt).
	if rep, _ = s.VerifyActivityChain(ctx, exp2, strings.Repeat("0", 64)); rep.OK {
		t.Fatalf("unknown head accepted: %+v", rep)
	}
}
