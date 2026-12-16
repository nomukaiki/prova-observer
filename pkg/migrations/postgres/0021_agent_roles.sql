-- Builder and reviewer agents (ADR 0042). Each MCP client has roles: a builder creates
-- proofs and evidence, a reviewer reviews other clients' proofs. Existing clients keep
-- what they could do before: build, not review.
ALTER TABLE agents
    ADD COLUMN roles text[] NOT NULL DEFAULT '{builder}'
        CHECK (roles <@ ARRAY['builder', 'reviewer']::text[] AND cardinality(roles) >= 1);

-- Which round of review a proof is: 1, or one more than the proof it supersedes. Reviewers
-- and builders read it so a disagreement does not go round for ever.
ALTER TABLE proofs ADD COLUMN round integer NOT NULL DEFAULT 1 CHECK (round >= 1);
WITH RECURSIVE chain AS (
    SELECT id, 1 AS round FROM proofs WHERE supersedes_id IS NULL
    UNION ALL
    SELECT p.id, c.round + 1 FROM proofs p JOIN chain c ON p.supersedes_id = c.id
)
UPDATE proofs p SET round = chain.round FROM chain WHERE chain.id = p.id AND chain.round > 1;

-- Structured review items: a thread can say how much it matters and what it is about, so
-- the builder fixes blockers first and an approval only follows a clean pass.
ALTER TABLE proof_comments
    ADD COLUMN severity text NOT NULL DEFAULT '' CHECK (severity IN ('', 'blocker', 'major', 'minor')),
    ADD COLUMN category text NOT NULL DEFAULT '' CHECK (category IN ('', 'flow', 'visual', 'copy', 'accessibility', 'other')),
    ADD CONSTRAINT proof_comments_item_thread CHECK (parent_id IS NULL OR (severity = '' AND category = ''));
