-- Storage history (ADR 0019): what each team stores at the end of each day (UTC), per
-- application and evidence kind. The worker rewrites today's rows every hour, so a day's
-- last snapshot stays. app_id is the nil uuid for proofs without an app. It has no foreign
-- key: a deleted app's rows count as proofs without an app, like its proofs.
CREATE TABLE usage_daily (
    org_id   uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    day      date NOT NULL,
    app_id   uuid NOT NULL,
    kind     text NOT NULL,
    bytes    bigint NOT NULL,
    items    integer NOT NULL,
    PRIMARY KEY (org_id, day, app_id, kind)
);

-- Rebuild the past from the evidence stored today: each item counts from the day it was
-- added. Evidence deleted before this migration is not in it.
INSERT INTO usage_daily (org_id, day, app_id, kind, bytes, items)
SELECT e.org_id, d.day::date, COALESCE(a.id, '00000000-0000-0000-0000-000000000000'::uuid), e.kind,
    sum(e.size_bytes + octet_length(e.body_text) + COALESCE(octet_length(e.body_json::text), 0)), count(*)
FROM evidence e
JOIN proofs p ON p.id = e.proof_id
LEFT JOIN apps a ON a.org_id = p.org_id AND p.app <> '' AND lower(a.name) = lower(p.app)
CROSS JOIN LATERAL generate_series((e.created_at AT TIME ZONE 'UTC')::date, (now() AT TIME ZONE 'UTC')::date - 1, interval '1 day') d(day)
WHERE e.state = 'ready'
GROUP BY 1, 2, 3, 4;
