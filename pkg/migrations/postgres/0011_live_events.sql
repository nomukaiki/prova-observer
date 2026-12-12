-- Live updates (ADR 0025): changes to what the web UI shows send a Postgres notification on
-- channel prova_live with the team and a topic, {"o":"<org id>","t":"proofs"}. Every api
-- process listens and tells the browsers of that team, which reload what they show. Triggers
-- catch every writer (api, worker, distributions); Postgres sends a notification only when
-- the transaction commits and merges identical payloads within one transaction.
-- Updates that only touch bookkeeping columns (sync and last-seen times) notify nothing.
CREATE FUNCTION prova_live_notify() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    rec  jsonb;
    org  uuid;
    skip text[] := ARRAY['updated_at', 'synced_at', 'last_seen_at'];
BEGIN
    IF TG_OP = 'DELETE' THEN
        rec := to_jsonb(OLD);
    ELSE
        rec := to_jsonb(NEW);
    END IF;
    IF TG_OP = 'UPDATE' AND (to_jsonb(OLD) - skip) = (rec - skip) THEN
        RETURN NULL;
    END IF;
    IF rec ? 'org_id' THEN
        org := (rec ->> 'org_id')::uuid;
    ELSIF rec ? 'proof_id' THEN
        SELECT p.org_id INTO org FROM proofs p WHERE p.id = (rec ->> 'proof_id')::uuid;
    ELSIF rec ? 'app_id' THEN
        SELECT a.org_id INTO org FROM apps a WHERE a.id = (rec ->> 'app_id')::uuid;
    END IF;
    IF org IS NOT NULL THEN
        PERFORM pg_notify('prova_live', json_build_object('o', org, 't', TG_ARGV[0])::text);
    END IF;
    RETURN NULL;
END;
$$;

CREATE TRIGGER proofs_live AFTER INSERT OR UPDATE OR DELETE ON proofs FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
CREATE TRIGGER proof_steps_live AFTER INSERT OR UPDATE OR DELETE ON proof_steps FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
CREATE TRIGGER proof_links_live AFTER INSERT OR UPDATE OR DELETE ON proof_links FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
CREATE TRIGGER evidence_live AFTER INSERT OR UPDATE OR DELETE ON evidence FOR EACH ROW EXECUTE FUNCTION prova_live_notify('proofs');
CREATE TRIGGER proof_comments_live AFTER INSERT OR UPDATE OR DELETE ON proof_comments FOR EACH ROW EXECUTE FUNCTION prova_live_notify('comments');
CREATE TRIGGER pull_requests_live AFTER INSERT OR UPDATE OR DELETE ON pull_requests FOR EACH ROW EXECUTE FUNCTION prova_live_notify('pulls');
CREATE TRIGGER repositories_live AFTER INSERT OR UPDATE OR DELETE ON repositories FOR EACH ROW EXECUTE FUNCTION prova_live_notify('apps');
CREATE TRIGGER apps_live AFTER INSERT OR UPDATE OR DELETE ON apps FOR EACH ROW EXECUTE FUNCTION prova_live_notify('apps');
CREATE TRIGGER app_members_live AFTER INSERT OR UPDATE OR DELETE ON app_members FOR EACH ROW EXECUTE FUNCTION prova_live_notify('apps');
CREATE TRIGGER agents_live AFTER INSERT OR UPDATE OR DELETE ON agents FOR EACH ROW EXECUTE FUNCTION prova_live_notify('agents');
