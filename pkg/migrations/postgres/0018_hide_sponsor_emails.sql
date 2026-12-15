-- Names stored with what agents did no longer carry their sponsor's e-mail address (ADR 0039):
-- "Claude (for ana@example.com)" becomes "Claude (for Ana Lima)", or "Claude" when that person
-- has no display name. Then every pull request comment is posted again, without addresses.
CREATE FUNCTION pg_temp.hide_sponsor_email(s text) RETURNS text LANGUAGE sql STABLE AS $$
    SELECT CASE
        WHEN m IS NULL THEN s
        ELSE left(s, length(s) - length(m[1])) || COALESCE(
            (SELECT ' (for ' || u.name || ')' FROM users u
              WHERE lower(u.email) = lower(m[2]) AND btrim(u.name) <> '' AND position('@' IN u.name) = 0
              ORDER BY u.last_login_at DESC NULLS LAST, u.created_at DESC LIMIT 1),
            '')
    END
    FROM (SELECT regexp_match(s, '(\s*\(for ([^()\s]+@[^()\s]+)\))$') AS m) x
$$;

UPDATE proofs SET author_name = pg_temp.hide_sponsor_email(author_name) WHERE author_name LIKE '%(for %@%)';
UPDATE proofs SET reviewer_name = pg_temp.hide_sponsor_email(reviewer_name) WHERE reviewer_name LIKE '%(for %@%)';
UPDATE proofs SET closer_name = pg_temp.hide_sponsor_email(closer_name) WHERE closer_name LIKE '%(for %@%)';
UPDATE proofs SET deleter_name = pg_temp.hide_sponsor_email(deleter_name) WHERE deleter_name LIKE '%(for %@%)';
UPDATE deleted_proofs SET deleter_name = pg_temp.hide_sponsor_email(deleter_name) WHERE deleter_name LIKE '%(for %@%)';
UPDATE deleted_proofs SET purger_name = pg_temp.hide_sponsor_email(purger_name) WHERE purger_name LIKE '%(for %@%)';
UPDATE proof_comments SET author_name = pg_temp.hide_sponsor_email(author_name) WHERE author_name LIKE '%(for %@%)';
UPDATE proof_comments SET resolved_by_name = pg_temp.hide_sponsor_email(resolved_by_name) WHERE resolved_by_name LIKE '%(for %@%)';
UPDATE proof_handoffs SET poster_name = pg_temp.hide_sponsor_email(poster_name) WHERE poster_name LIKE '%(for %@%)';

DROP FUNCTION pg_temp.hide_sponsor_email(text);

-- Post every summary comment again: the worker renders it from the names above, and one
-- whose comment was deleted on GitHub is posted afresh. Spread out to stay under GitHub's
-- rate limits.
INSERT INTO jobs (kind, key, payload, run_at)
SELECT 'pr_comment', c.pull_request_id::text, jsonb_build_object('pull_request_id', c.pull_request_id),
       now() + make_interval(secs => 30 + 2 * (row_number() OVER (ORDER BY c.updated_at DESC))::int)
FROM pr_comments c
ON CONFLICT (kind, key) DO UPDATE SET run_at = EXCLUDED.run_at, attempts = 0;
