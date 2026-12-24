-- +goose Up
-- The core of the service desk (ADR 0074). This is not inventory: nothing here is a
-- claim about equipment, so the single-writer and nothing-is-deleted rules (ADR 0005)
-- do not apply, and the reconcile engine writes none of it. The tables are in the backup
-- like the rest of the database (ADR 0021).
--
-- What people write, and who they are, lives in columns commented "erasable": they are
-- nullable, so that a ticket can be anonymised without losing its history. Actors
-- ("user:<subject>", "token:<id>") are the pseudonymous identifiers the audit log keeps
-- too, and stay. desk_events holds identifiers, states and sizes only, never text, and is
-- append-only.

-- Ticket keys: REQ-000123, INC-000045. One sequence for both kinds.
CREATE SEQUENCE desk_ticket_key_seq;

-- Every set of definitions that was ever in force; the one in force is the highest
-- revision. A ticket keeps the revision it was filed under.
CREATE TABLE desk_definitions (
    revision     bigint      PRIMARY KEY CHECK (revision > 0),
    digest       text        NOT NULL CHECK (digest ~ '^sha256:[0-9a-f]{64}$'),
    content      jsonb       NOT NULL, -- {"files": {name: text}}, as validated
    activated_at timestamptz NOT NULL DEFAULT now()
);

-- The groups of the set in force, for the queries that decide who sees a ticket.
-- Replaced as a whole by each activation.
CREATE TABLE desk_groups (
    name     text   PRIMARY KEY,
    revision bigint NOT NULL REFERENCES desk_definitions (revision),
    label    jsonb  NOT NULL
);

CREATE TABLE desk_group_members (
    group_name text NOT NULL REFERENCES desk_groups (name) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('person', 'source')),
    member     text NOT NULL CHECK (member <> ''),
    PRIMARY KEY (group_name, kind, member),
    CHECK (kind <> 'person' OR member = lower(member))
);
CREATE INDEX desk_group_members_member ON desk_group_members (kind, member);

CREATE TABLE desk_tickets (
    id                  uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    key                 text        NOT NULL UNIQUE CHECK (key ~ '^(REQ|INC)-[0-9]{6,}$'),
    kind                text        NOT NULL CHECK (kind IN ('request', 'incident')),
    type_key            text        NOT NULL,
    definition_revision bigint      NOT NULL REFERENCES desk_definitions (revision),
    type_digest         text        NOT NULL,
    state               text        NOT NULL CHECK (state IN ('awaiting_approval', 'open', 'in_progress',
                                        'on_hold', 'resolved', 'closed', 'rejected', 'cancelled')),
    hold_reason         text        CHECK (hold_reason IN ('requester', 'provider', 'internal')),
    title               text        CHECK (char_length(title) BETWEEN 1 AND 200),
    form                jsonb,
    resolution          text,
    amount_cents        bigint      CHECK (amount_cents >= 0),
    currency            text        CHECK (currency ~ '^[A-Z]{3}$'),
    requester_email     text        CHECK (requester_email = lower(requester_email)),
    requester_name      text,
    requester_sub       text,
    filed_by_actor      text        NOT NULL,
    filed_by_email      text        CHECK (filed_by_email = lower(filed_by_email)),
    filed_via           text        NOT NULL CHECK (filed_via IN ('portal', 'api', 'mcp')),
    group_name          text,
    follow_up_of        uuid        REFERENCES desk_tickets (id),
    idempotency_key     text        CHECK (char_length(idempotency_key) BETWEEN 1 AND 200),
    idempotency_digest  text,
    version             integer     NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    resolved_at         timestamptz,
    closed_at           timestamptz,
    anonymised_at       timestamptz,
    CHECK ((kind = 'request') = (key LIKE 'REQ-%')),
    CHECK ((state = 'on_hold') = (hold_reason IS NOT NULL)),
    -- Somebody and something, until the ticket is anonymised. A future colleague has
    -- a name and no address yet.
    CHECK (anonymised_at IS NOT NULL OR title IS NOT NULL),
    CHECK (anonymised_at IS NOT NULL OR requester_email IS NOT NULL OR requester_name IS NOT NULL)
);
CREATE UNIQUE INDEX desk_tickets_idempotency ON desk_tickets (filed_by_actor, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX desk_tickets_requester ON desk_tickets (requester_email, created_at DESC);
CREATE INDEX desk_tickets_filer ON desk_tickets (filed_by_email, created_at DESC) WHERE filed_by_email IS NOT NULL;
CREATE INDEX desk_tickets_queue ON desk_tickets (group_name, state, updated_at DESC);

-- One line of the approval plan. Lines of one stage run side by side.
CREATE TABLE desk_approvals (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id        uuid        NOT NULL REFERENCES desk_tickets (id),
    stage            integer     NOT NULL CHECK (stage > 0),
    line             integer     NOT NULL CHECK (line > 0),
    group_name       text        NOT NULL,
    fallback         text[]      NOT NULL DEFAULT '{}', -- in order
    state            text        NOT NULL CHECK (state IN ('pending', 'requested', 'approved', 'rejected', 'cancelled')),
    blocked          boolean     NOT NULL DEFAULT false, -- nobody eligible to decide
    requested_at     timestamptz,
    due_at           timestamptz,
    reminded_at      timestamptz,
    decided_at       timestamptz,
    decided_by_actor text,
    decided_by_email text        CHECK (decided_by_email = lower(decided_by_email)),
    decided_by_name  text,
    comment          text,
    form_digest      text,       -- what the decision was taken on
    UNIQUE (ticket_id, stage, line),
    CHECK ((state IN ('approved', 'rejected')) = (decided_at IS NOT NULL)),
    CHECK ((decided_at IS NULL) = (decided_by_actor IS NULL))
);
-- A person decides at most one line of a ticket.
CREATE UNIQUE INDEX desk_approvals_one_decision ON desk_approvals (ticket_id, decided_by_actor) WHERE decided_by_actor IS NOT NULL;
CREATE INDEX desk_approvals_waiting ON desk_approvals (group_name) WHERE state = 'requested';

CREATE TABLE desk_tasks (
    id            uuid    PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id     uuid    NOT NULL REFERENCES desk_tickets (id),
    seq           integer NOT NULL CHECK (seq > 0),
    key           text    NOT NULL, -- the task in the definition
    kind          text    NOT NULL CHECK (kind IN ('internal', 'external')),
    group_name    text,
    provider      text,
    state         text    NOT NULL CHECK (state IN ('pending', 'open', 'waiting_external', 'done', 'cancelled')),
    external_ref  text,
    external_url  text,
    handoff_text  text,   -- what was handed to the provider
    result_note   text,
    opened_at     timestamptz,
    handed_at     timestamptz,
    done_at       timestamptz,
    done_by_actor text,
    UNIQUE (ticket_id, seq),
    CHECK ((kind = 'external') = (provider IS NOT NULL))
);
CREATE INDEX desk_tasks_waiting ON desk_tasks (group_name, state) WHERE state IN ('open', 'waiting_external');

CREATE TABLE desk_comments (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id       uuid        NOT NULL REFERENCES desk_tickets (id),
    visibility      text        NOT NULL CHECK (visibility IN ('public', 'internal')),
    purpose         text        NOT NULL DEFAULT 'note' CHECK (purpose IN ('note', 'decision_brief',
                                    'agent_status', 'handoff_draft', 'public_reply_draft')),
    author_actor    text        NOT NULL,
    author_kind     text        NOT NULL CHECK (author_kind IN ('user', 'token', 'system', 'provider')),
    author_email    text        CHECK (author_email = lower(author_email)),
    author_name     text,
    body            text        CHECK (char_length(body) BETWEEN 1 AND 10000),
    idempotency_key text        CHECK (char_length(idempotency_key) BETWEEN 1 AND 200),
    created_at      timestamptz NOT NULL DEFAULT now(),
    erased_at       timestamptz,
    CHECK (erased_at IS NOT NULL OR body IS NOT NULL)
);
CREATE INDEX desk_comments_ticket ON desk_comments (ticket_id, created_at);
CREATE UNIQUE INDEX desk_comments_idempotency ON desk_comments (ticket_id, author_actor, idempotency_key) WHERE idempotency_key IS NOT NULL;

CREATE TABLE desk_events (
    id        bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ticket_id uuid        NOT NULL REFERENCES desk_tickets (id),
    at        timestamptz NOT NULL DEFAULT now(),
    actor     text        NOT NULL,
    kind      text        NOT NULL CHECK (kind ~ '^[a-z_]+\.[a-z_]+$'),
    data      jsonb       NOT NULL DEFAULT '{}' -- ids, states, counts and sizes
);
CREATE INDEX desk_events_ticket ON desk_events (ticket_id, id);

-- +goose StatementBegin
CREATE FUNCTION desk_events_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'desk_events is append-only (% refused)', TG_OP USING ERRCODE = 'insufficient_privilege';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER desk_events_no_change BEFORE UPDATE OR DELETE ON desk_events
    FOR EACH ROW EXECUTE FUNCTION desk_events_append_only();
CREATE TRIGGER desk_events_no_truncate BEFORE TRUNCATE ON desk_events
    FOR EACH STATEMENT EXECUTE FUNCTION desk_events_append_only();

-- Messages to send, written in the transaction of what they tell about.
CREATE TABLE desk_outbox (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ticket_id       uuid        REFERENCES desk_tickets (id), -- none for a message about the definitions
    event_id        bigint      REFERENCES desk_events (id),
    channel         text        NOT NULL CHECK (channel IN ('email', 'webhook')),
    template        text        NOT NULL,
    recipient       text,
    dedupe_key      text        NOT NULL UNIQUE,
    payload         jsonb       NOT NULL DEFAULT '{}', -- ids, keys and states
    state           text        NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'sent', 'failed', 'dead')),
    attempts        integer     NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error      text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    sent_at         timestamptz
);
CREATE INDEX desk_outbox_due ON desk_outbox (next_attempt_at) WHERE state = 'pending';

COMMENT ON COLUMN desk_tickets.title IS 'erasable';
COMMENT ON COLUMN desk_tickets.form IS 'erasable';
COMMENT ON COLUMN desk_tickets.resolution IS 'erasable';
COMMENT ON COLUMN desk_tickets.requester_email IS 'erasable';
COMMENT ON COLUMN desk_tickets.requester_name IS 'erasable';
COMMENT ON COLUMN desk_tickets.requester_sub IS 'erasable';
COMMENT ON COLUMN desk_tickets.filed_by_email IS 'erasable';
COMMENT ON COLUMN desk_tickets.idempotency_digest IS 'erasable'; -- a hash of the above
COMMENT ON COLUMN desk_approvals.decided_by_email IS 'erasable';
COMMENT ON COLUMN desk_approvals.decided_by_name IS 'erasable';
COMMENT ON COLUMN desk_approvals.comment IS 'erasable';
COMMENT ON COLUMN desk_tasks.handoff_text IS 'erasable';
COMMENT ON COLUMN desk_tasks.result_note IS 'erasable';
COMMENT ON COLUMN desk_comments.author_email IS 'erasable';
COMMENT ON COLUMN desk_comments.author_name IS 'erasable';
COMMENT ON COLUMN desk_comments.body IS 'erasable';
COMMENT ON COLUMN desk_outbox.recipient IS 'erasable';
COMMENT ON COLUMN desk_outbox.last_error IS 'erasable'; -- a mail server quotes addresses

-- +goose Down
DROP TABLE desk_outbox;
DROP TABLE desk_events;
DROP FUNCTION desk_events_append_only();
DROP TABLE desk_comments;
DROP TABLE desk_tasks;
DROP TABLE desk_approvals;
DROP TABLE desk_tickets;
DROP TABLE desk_group_members;
DROP TABLE desk_groups;
DROP TABLE desk_definitions;
DROP SEQUENCE desk_ticket_key_seq;
