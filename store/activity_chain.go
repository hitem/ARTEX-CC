package store

// Tamper-evident activity log (fork addition, migration 0017).
//
// Every activity row stores row_hash = sha256(prev_hash, exploration_id, worker, kind, tool,
// is_error, summary, detail, created_at) and the row_hash of the engagement's previous row as
// prev_hash. An advisory lock per engagement keeps each chain linear under concurrent writers.
// The verifier recomputes every link: an edited row fails its own hash, a deleted or re-ordered
// row breaks the next prev_hash, and a row written past ARTEX (no hash after the chain began) is
// reported too. Rows from before the upgrade carry no hash and are counted as legacy.
//
// node_id is left out on purpose: ON DELETE SET NULL changes it legitimately.
//
// Limits: anyone who can write the database can rebuild the whole chain. To catch that, keep
// the head hash outside the database (artex_snapshot.py writes it into each snapshot) and
// compare it later: a rewritten history no longer contains the old head.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// activityLockClass is the first key of pg_advisory_xact_lock(int, int): "ACT".
const activityLockClass = 0x414354

type activityHashInput struct {
	Prev          string `json:"prev"`
	ExplorationID int64  `json:"exploration_id"`
	Worker        string `json:"worker"`
	Kind          string `json:"kind"`
	Tool          string `json:"tool"`
	IsError       bool   `json:"is_error"`
	Summary       string `json:"summary"`
	Detail        string `json:"detail"`
	CreatedAt     string `json:"created_at"`
}

// activityTime is the stored timestamp's canonical text: UTC, microseconds (Postgres precision).
func activityTime(t time.Time) string {
	return t.UTC().Truncate(time.Microsecond).Format("2006-01-02T15:04:05.000000Z")
}

func activityHash(prev string, explorationID int64, worker, kind, tool string, isError bool, summary, detail string, at time.Time) string {
	b, _ := json.Marshal(activityHashInput{
		Prev: prev, ExplorationID: explorationID, Worker: worker, Kind: kind, Tool: tool,
		IsError: isError, Summary: summary, Detail: detail, CreatedAt: activityTime(at),
	})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// insertChainedActivity appends one row to the engagement's chain inside its own transaction.
func (s *Store) insertChainedActivity(ctx context.Context, explorationID, nodeID int64, worker, kind, tool string, isError bool, summary, detail string) (int64, error) {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::int, $2::int)`, activityLockClass, int32(explorationID)); err != nil {
		return 0, fmt.Errorf("activity chain lock: %w", err)
	}
	var prev sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT row_hash FROM activity
		WHERE exploration_id = $1 AND row_hash IS NOT NULL ORDER BY id DESC LIMIT 1`, explorationID).Scan(&prev)
	if err != nil && err != sql.ErrNoRows {
		return 0, fmt.Errorf("activity chain head: %w", err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	h := activityHash(prev.String, explorationID, worker, kind, tool, isError, summary, detail, at)

	var id int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO activity (exploration_id, node_id, worker, kind, tool, is_error, summary, detail, created_at, prev_hash, row_hash)
		VALUES ($1, NULLIF($2, 0), $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id`,
		explorationID, nodeID, worker, kind, tool, isError, summary, detail, at, prev.String, h,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// VerifyActivityChain recomputes an engagement's activity chain and names the first broken row.
// A non-empty expectHead must still be part of the chain (detects a rewritten history).
func (s *Store) VerifyActivityChain(ctx context.Context, explorationID int64, expectHead string) (*tools.ActivityChainReport, error) {
	rep := &tools.ActivityChainReport{
		ExplorationID: explorationID, OK: true,
		Note: "Each row's hash covers its content and the previous row's hash. Keep head_hash outside the " +
			"database (snapshots do) and pass it as expect_head later to detect a rebuilt history.",
	}
	rows, err := s.QueryContext(ctx, `
		SELECT id, COALESCE(worker,''), COALESCE(kind,''), COALESCE(tool,''), is_error,
		       COALESCE(summary,''), COALESCE(detail,''), created_at, prev_hash, row_hash
		FROM activity WHERE exploration_id = $1 ORDER BY id`, explorationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	started, sawHead := false, expectHead == ""
	prev := ""
	for rows.Next() {
		var (
			id                                  int64
			worker, kind, tool, summary, detail string
			isError                             bool
			at                                  time.Time
			prevHash, rowHash                   sql.NullString
		)
		if err := rows.Scan(&id, &worker, &kind, &tool, &isError, &summary, &detail, &at, &prevHash, &rowHash); err != nil {
			return nil, err
		}
		rep.Rows++
		if !rowHash.Valid || rowHash.String == "" {
			if !started {
				rep.Legacy++
				continue
			}
			chainFail(rep, id, "row has no hash although the chain had begun: written past ARTEX")
			continue
		}
		started = true
		rep.Chained++
		if prevHash.String != prev {
			chainFail(rep, id, "prev_hash does not match the previous row: a row before it was deleted, inserted or reordered")
		}
		if activityHash(prevHash.String, explorationID, worker, kind, tool, isError, summary, detail, at) != rowHash.String {
			chainFail(rep, id, "content does not match its hash: the row was edited")
		}
		if rowHash.String == expectHead {
			sawHead = true
		}
		prev = rowHash.String
		rep.HeadID, rep.HeadHash = id, rowHash.String
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !sawHead {
		chainFail(rep, 0, "the expected head hash is not in the chain: the history was rebuilt or rows at its end were removed")
	}
	return rep, nil
}

// chainFail records the first problem only.
func chainFail(r *tools.ActivityChainReport, id int64, problem string) {
	if !r.OK {
		return
	}
	r.OK, r.BrokenAt, r.Problem = false, id, problem
}

// Store satisfies tools.ActivityVerifier (an optional interface, so tools.Store stays as it is).
var _ tools.ActivityVerifier = (*Store)(nil)
