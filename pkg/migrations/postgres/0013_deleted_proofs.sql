-- Who moved a proof to the trash, and a short record of every proof deleted for good, so an
-- old link to it (a pull request's Proof section) can say what happened (ADR 0028).
ALTER TABLE proofs
    ADD COLUMN deleter_kind text NOT NULL DEFAULT '',
    ADD COLUMN deleter_id   text NOT NULL DEFAULT '',
    ADD COLUMN deleter_name text NOT NULL DEFAULT '';

CREATE TABLE deleted_proofs (
    id            uuid PRIMARY KEY,
    org_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    title         text NOT NULL,
    app           text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL,
    -- When and by whom it went to the trash (equal to purged_* when deleted for good at once).
    deleted_at    timestamptz NOT NULL,
    deleter_kind  text NOT NULL DEFAULT '',
    deleter_id    text NOT NULL DEFAULT '',
    deleter_name  text NOT NULL DEFAULT '',
    -- Who deleted it for good; empty when the trash emptied itself after 30 days.
    purged_at     timestamptz NOT NULL DEFAULT now(),
    purger_kind   text NOT NULL DEFAULT '',
    purger_id     text NOT NULL DEFAULT '',
    purger_name   text NOT NULL DEFAULT '',
    -- The repositories and pull requests it was linked to: [{"repository": "o/n", "number": 12, "title": "...", "url": "..."}].
    links         jsonb NOT NULL DEFAULT '[]'
);
CREATE INDEX deleted_proofs_org_idx ON deleted_proofs (org_id, purged_at DESC);
