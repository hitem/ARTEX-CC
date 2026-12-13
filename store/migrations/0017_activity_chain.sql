-- Fork addition: tamper-evident activity log (store/activity_chain.go). Each row stores its own
-- hash and the previous row's hash of the same engagement. Rows from before this migration keep
-- NULL and are reported as legacy (not covered).
ALTER TABLE activity ADD COLUMN IF NOT EXISTS prev_hash TEXT;
ALTER TABLE activity ADD COLUMN IF NOT EXISTS row_hash TEXT;
