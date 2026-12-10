-- Applications (ADR 0017): the app labels on proofs become a team's registered apps, each
-- with its repositories and automation settings. proofs.app keeps the app's name (matched
-- case-insensitively), so the wire format and agents' `app` argument do not change.
CREATE TABLE apps (
    id                uuid PRIMARY KEY,
    org_id            uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name              text NOT NULL,
    description       text NOT NULL DEFAULT '',
    -- Move proofs out of the Inbox when all their pull requests merged / closed.
    archive_on_merge  boolean NOT NULL DEFAULT true,
    archive_on_close  boolean NOT NULL DEFAULT true,
    -- Keep Prova's summary comment on the app's pull requests.
    pr_comment        boolean NOT NULL DEFAULT true,
    -- Proof check mode when a repository has no .prova.yml: '' (remind), remind, block, off.
    proof_check       text NOT NULL DEFAULT '' CHECK (proof_check IN ('', 'remind', 'block', 'off')),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX apps_org_name_idx ON apps (org_id, lower(name));

-- A repository belongs to at most one app; its proofs without an app inherit it.
ALTER TABLE repositories ADD COLUMN app_id uuid REFERENCES apps (id) ON DELETE SET NULL;
CREATE INDEX repositories_app_idx ON repositories (app_id) WHERE app_id IS NOT NULL;

-- One app per label in use, spelled as its earliest proof spelled it.
INSERT INTO apps (id, org_id, name, created_at)
SELECT gen_random_uuid(), org_id, (array_agg(app ORDER BY created_at))[1], min(created_at)
FROM proofs WHERE app <> '' GROUP BY org_id, lower(app);

UPDATE proofs p SET app = a.name FROM apps a
WHERE a.org_id = p.org_id AND lower(a.name) = lower(p.app) AND p.app <> a.name;

-- A repository whose labelled proofs all carry one app belongs to that app.
UPDATE repositories r SET app_id = a.id
FROM (
    SELECT l.repository_id, min(p.org_id::text)::uuid AS org_id, min(lower(p.app)) AS app
    FROM proof_links l JOIN proofs p ON p.id = l.proof_id
    WHERE p.app <> ''
    GROUP BY l.repository_id
    HAVING count(DISTINCT lower(p.app)) = 1
) x JOIN apps a ON a.org_id = x.org_id AND lower(a.name) = x.app
WHERE r.id = x.repository_id;

-- Proofs without an app take the app of the repository they link to.
UPDATE proofs p SET app = a.name
FROM proof_links l JOIN repositories r ON r.id = l.repository_id JOIN apps a ON a.id = r.app_id
WHERE l.proof_id = p.id AND p.app = '';
