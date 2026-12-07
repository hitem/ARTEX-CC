-- Fork addition: a conversation thread per finding. The operator asks for a retest, a PoC or more
-- detail on the finding page; a focused agent run does it and answers here (add_finding_note).
CREATE TABLE IF NOT EXISTS finding_notes (
    id          BIGSERIAL PRIMARY KEY,
    finding_id  BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    author      TEXT NOT NULL DEFAULT 'operator',  -- operator or agent
    kind        TEXT NOT NULL DEFAULT 'note',      -- note, retest_request, question, answer, retest, poc, info
    body        TEXT NOT NULL DEFAULT '',
    launch_id   TEXT NOT NULL DEFAULT '',          -- the browser-started run it belongs to, if any
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_finding_notes_finding ON finding_notes(finding_id, id);
