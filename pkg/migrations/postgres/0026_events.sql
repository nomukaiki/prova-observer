-- MCP events (ADR 0051): agents subscribe to what happens to proofs and are told when it does.
-- Off for a team until an admin turns it on; while off, nothing is recorded.
CREATE TABLE team_events (
    org_id     uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    enabled    boolean NOT NULL DEFAULT false,
    -- The team's last event number. Numbers come from this row rather than a sequence: its
    -- row lock makes them visible in order, so a reader that has seen n never misses n-1.
    last_seq   bigint NOT NULL DEFAULT 0,
    -- Events up to this number were deleted (retention, or events turned off).
    pruned_seq bigint NOT NULL DEFAULT 0,
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- What happened, by id only: titles, notes and comments are read through the API.
CREATE TABLE proof_events (
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    seq        bigint NOT NULL,
    id         uuid NOT NULL DEFAULT gen_random_uuid(),
    name       text NOT NULL CHECK (name IN ('proof.reviewed', 'proof.ready_for_review', 'comment.created')),
    proof_id   uuid NOT NULL REFERENCES proofs (id) ON DELETE CASCADE,
    comment_id uuid REFERENCES proof_comments (id) ON DELETE CASCADE,
    verdict    text NOT NULL DEFAULT '',
    actor_kind text NOT NULL,
    actor_id   text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, seq)
);
CREATE INDEX proof_events_proof_idx ON proof_events (proof_id);
CREATE INDEX proof_events_comment_idx ON proof_events (comment_id) WHERE comment_id IS NOT NULL;
CREATE INDEX proof_events_created_idx ON proof_events (created_at);

-- Webhook subscriptions of agents. Keyed by (agent, url, name, arguments), which id hashes.
CREATE TABLE event_subscriptions (
    id                 text PRIMARY KEY,
    org_id             uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    agent_id           uuid NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    -- The public id of the agent token that subscribed; a new token ends the subscription.
    credential         text NOT NULL DEFAULT '',
    name               text NOT NULL,
    filter             jsonb NOT NULL DEFAULT '{}',
    url                text NOT NULL CHECK (length(url) <= 2000),
    -- Signing secrets chosen by the subscriber, sealed with a key derived from PROVA_SIGNING_KEY.
    secret_sealed      bytea NOT NULL,
    old_secret_sealed  bytea,
    old_secret_until   timestamptz,
    -- Events up to this number are delivered, queued in event_deliveries or did not match.
    position           bigint NOT NULL,
    verified_at        timestamptz NOT NULL,
    expires_at         timestamptz NOT NULL,
    -- False: delivery is suspended after lasting failures, until the subscriber refreshes.
    active             boolean NOT NULL DEFAULT true,
    leased_until       timestamptz NOT NULL DEFAULT now(),
    last_delivery_at   timestamptz,
    last_error         text NOT NULL DEFAULT '',
    failed_since       timestamptz,
    failures           integer NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX event_subscriptions_agent_idx ON event_subscriptions (agent_id);
CREATE INDEX event_subscriptions_org_idx ON event_subscriptions (org_id);

CREATE TABLE event_deliveries (
    subscription_id text NOT NULL REFERENCES event_subscriptions (id) ON DELETE CASCADE,
    seq             bigint NOT NULL,
    attempts        integer NOT NULL DEFAULT 0,
    run_at          timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (subscription_id, seq)
);
CREATE INDEX event_deliveries_run_idx ON event_deliveries (run_at);

CREATE FUNCTION prova_record_event(org uuid, event text, proof uuid, comment uuid, verdict text, actor_kind text, actor_id text)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    n bigint;
BEGIN
    UPDATE team_events t SET last_seq = t.last_seq + 1 WHERE t.org_id = org AND t.enabled RETURNING t.last_seq INTO n;
    IF n IS NOT NULL THEN
        INSERT INTO proof_events (org_id, seq, name, proof_id, comment_id, verdict, actor_kind, actor_id)
        VALUES (org, n, event, proof, comment, verdict, actor_kind, actor_id);
    END IF;
END;
$$;

CREATE FUNCTION prova_proof_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status <> 'draft' AND NEW.review = '' AND (TG_OP = 'INSERT' OR OLD.status = 'draft') THEN
        PERFORM prova_record_event(NEW.org_id, 'proof.ready_for_review', NEW.id, NULL, '', NEW.author_kind, NEW.author_id);
    END IF;
    IF NEW.review <> '' AND (TG_OP = 'INSERT' OR NEW.review <> OLD.review OR NEW.reviewed_at IS DISTINCT FROM OLD.reviewed_at) THEN
        PERFORM prova_record_event(NEW.org_id, 'proof.reviewed', NEW.id, NULL, NEW.review, NEW.reviewer_kind, NEW.reviewer_id);
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION prova_comment_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM prova_record_event(NEW.org_id, 'comment.created', NEW.proof_id, NEW.id, '', NEW.author_kind, NEW.author_id);
    RETURN NULL;
END;
$$;

CREATE TRIGGER proofs_event AFTER INSERT OR UPDATE OF status, review, reviewed_at ON proofs FOR EACH ROW EXECUTE FUNCTION prova_proof_event();
CREATE TRIGGER proof_comments_event AFTER INSERT ON proof_comments FOR EACH ROW EXECUTE FUNCTION prova_comment_event();
