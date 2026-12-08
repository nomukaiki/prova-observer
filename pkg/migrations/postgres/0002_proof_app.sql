-- The application or component a proof tests, for repositories that hold several (ADR 0011).
ALTER TABLE proofs ADD COLUMN app text NOT NULL DEFAULT '';
CREATE INDEX proofs_org_app_idx ON proofs (org_id, app) WHERE app <> '';
