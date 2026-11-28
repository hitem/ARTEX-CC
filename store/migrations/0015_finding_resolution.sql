-- Resolution of real findings: remediated (fixed and verified by retest) or
-- accepted_risk (the owner accepts it). Unlike dismissal these are not false
-- positives; resolved findings stay in exports and reports.
ALTER TABLE findings
    ADD COLUMN IF NOT EXISTS resolved_at      TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS resolution_note  TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_findings_resolved ON findings(resolved_at) WHERE resolved_at IS NOT NULL;
