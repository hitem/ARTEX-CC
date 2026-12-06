package traffic

// Fork addition: tag each recorded exchange with the engagement that was active when it was
// captured and, for requests from a run box (tooling/run), the run it came from. Tags live in
// their own table so the upstream exchanges schema is unchanged; exchanges recorded before
// tagging, or by paths that do not pass a client, simply have no tag row.

import (
	"database/sql"
	"net"
	"strings"
	"sync/atomic"
)

const tagsSchema = `
CREATE TABLE IF NOT EXISTS exchange_tags (
  id     TEXT PRIMARY KEY,
  task   INTEGER NOT NULL DEFAULT 0,
  run    TEXT NOT NULL DEFAULT '',
  client TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_tags_task ON exchange_tags(task);
CREATE INDEX IF NOT EXISTS idx_tags_run  ON exchange_tags(run);
`

// Tagger maps a client address (IP, no port) to the active engagement's task id and the run that
// owns the address ("" when none).
type Tagger func(clientIP string) (taskID int64, run string)

type tagState struct {
	fn    atomic.Pointer[Tagger]
	ready atomic.Bool
}

// SetTagger installs the tagger and creates the tag table.
func (t *Traffic) SetTagger(fn Tagger) error {
	if t == nil {
		return nil
	}
	if err := t.ensureTags(); err != nil {
		return err
	}
	t.tags.fn.Store(&fn)
	return nil
}

func (t *Traffic) ensureTags() error {
	if t.tags.ready.Load() {
		return nil
	}
	if _, err := t.db.Exec(tagsSchema); err != nil {
		return err
	}
	t.tags.ready.Store(true)
	return nil
}

// clientIP returns the IP of a "host:port" remote address, or "".
func clientIP(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	if ip := net.ParseIP(strings.TrimSpace(host)); ip != nil {
		return ip.String()
	}
	return ""
}

// writeTag stores the tag of one exchange inside its recording transaction. A missing tagger or
// an untaggable exchange writes nothing; a failure is returned so the caller can log it, but the
// exchange itself is still recorded.
func (t *Traffic) writeTag(tx *sql.Tx, id, client string) error {
	p := t.tags.fn.Load()
	if p == nil {
		return nil
	}
	task, run := (*p)(client)
	if task == 0 && run == "" {
		return nil
	}
	_, err := tx.Exec(`INSERT OR REPLACE INTO exchange_tags(id,task,run,client) VALUES(?,?,?,?)`, id, task, run, client)
	return err
}

// TagGroup is the traffic of one engagement and run.
type TagGroup struct {
	TaskID   int64  `json:"task_id"`
	Run      string `json:"run"`
	Requests int    `json:"requests"`
	Hosts    int    `json:"hosts"`
	Errors   int    `json:"errors"` // status >= 400 or no response
	First    int64  `json:"first"`  // unix seconds
	Last     int64  `json:"last"`
}

// TagSummary returns request counts per engagement and run, plus one group (task 0, run "")
// for exchanges without a tag (recorded before tagging or by untagged paths).
func (t *Traffic) TagSummary() ([]TagGroup, error) {
	if t == nil {
		return nil, nil
	}
	if err := t.ensureTags(); err != nil {
		return nil, err
	}
	rows, err := t.db.Query(`
SELECT COALESCE(g.task,0), COALESCE(g.run,''), COUNT(*), COUNT(DISTINCT e.host),
       SUM(CASE WHEN e.status >= 400 OR e.status = 0 THEN 1 ELSE 0 END), MIN(e.ts), MAX(e.ts)
FROM exchanges e LEFT JOIN exchange_tags g ON g.id = e.id
GROUP BY 1, 2 ORDER BY 7 DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagGroup
	for rows.Next() {
		var g TagGroup
		var first, last sql.NullInt64
		if err := rows.Scan(&g.TaskID, &g.Run, &g.Requests, &g.Hosts, &g.Errors, &first, &last); err != nil {
			return nil, err
		}
		g.First, g.Last = first.Int64, last.Int64
		out = append(out, g)
	}
	return out, rows.Err()
}

// TagHost is one host's share of a run's or engagement's traffic.
type TagHost struct {
	Host     string `json:"host"`
	Requests int    `json:"requests"`
	Errors   int    `json:"errors"`
}

// TaggedHosts lists hosts by request count for a run (run != "") or else an engagement.
func (t *Traffic) TaggedHosts(taskID int64, run string, limit int) ([]TagHost, error) {
	if t == nil {
		return nil, nil
	}
	if err := t.ensureTags(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	col, val := "g.task", any(taskID)
	if run != "" {
		col, val = "g.run", run
	}
	rows, err := t.db.Query(`
SELECT e.host, COUNT(*), SUM(CASE WHEN e.status >= 400 OR e.status = 0 THEN 1 ELSE 0 END)
FROM exchange_tags g JOIN exchanges e ON e.id = g.id
WHERE `+col+` = ? GROUP BY e.host ORDER BY 2 DESC LIMIT ?`, val, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagHost
	for rows.Next() {
		var h TagHost
		if err := rows.Scan(&h.Host, &h.Requests, &h.Errors); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
