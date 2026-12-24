-- +goose Up
-- What the engine of the service desk adds to its core (ADR 0074): the fingerprint of a
-- form, who a future colleague is, who holds an approval line, and the freezing of what a
-- ticket was filed with.

ALTER TABLE desk_tickets
    ADD COLUMN form_digest    text CHECK (form_digest ~ '^sha256:[0-9a-f]{64}$'),
    ADD COLUMN arrival_date   date,
    ADD COLUMN arrival_entity text CHECK (char_length(arrival_entity) BETWEEN 1 AND 200);
COMMENT ON COLUMN desk_tickets.form_digest IS 'erasable'; -- a hash of the form
COMMENT ON COLUMN desk_tickets.arrival_date IS 'erasable';
COMMENT ON COLUMN desk_tickets.arrival_entity IS 'erasable';

-- The group that decides a line now: its own, or the first of its fallbacks that holds
-- somebody who may. None while it is not requested, once decided, or when it is blocked.
-- It is what lists and messages read; a decision works it out again.
ALTER TABLE desk_approvals ADD COLUMN holder text, ADD COLUMN due_days integer NOT NULL DEFAULT 0 CHECK (due_days >= 0);
CREATE INDEX desk_approvals_holder ON desk_approvals (holder) WHERE state = 'requested';

-- A person decides at most one line of a ticket, also under a second account.
CREATE UNIQUE INDEX desk_approvals_one_person ON desk_approvals (ticket_id, decided_by_email) WHERE decided_by_email IS NOT NULL;

-- A ticket keeps what it was filed with: what was asked, for whom, by whom and under
-- which definitions. Anonymisation may blank what is personal. The address of a
-- beneficiary who had none (a future colleague) may be set once they have one.
-- +goose StatementBegin
CREATE FUNCTION desk_tickets_frozen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (NEW.key, NEW.kind, NEW.type_key, NEW.definition_revision, NEW.type_digest, NEW.amount_cents, NEW.currency,
            NEW.filed_by_actor, NEW.filed_via)
        IS DISTINCT FROM (OLD.key, OLD.kind, OLD.type_key, OLD.definition_revision, OLD.type_digest, OLD.amount_cents,
            OLD.currency, OLD.filed_by_actor, OLD.filed_via)
        OR (NEW.form IS NOT NULL AND NEW.form IS DISTINCT FROM OLD.form)
        OR (NEW.form_digest IS NOT NULL AND NEW.form_digest IS DISTINCT FROM OLD.form_digest)
        OR (NEW.filed_by_email IS NOT NULL AND NEW.filed_by_email IS DISTINCT FROM OLD.filed_by_email)
        OR (NEW.requester_email IS NOT NULL AND OLD.requester_email IS NOT NULL AND NEW.requester_email <> OLD.requester_email)
        OR (NEW.requester_name IS NOT NULL AND NEW.requester_name IS DISTINCT FROM OLD.requester_name)
        OR (NEW.requester_sub IS NOT NULL AND NEW.requester_sub IS DISTINCT FROM OLD.requester_sub)
        OR (NEW.arrival_date IS NOT NULL AND NEW.arrival_date IS DISTINCT FROM OLD.arrival_date)
        OR (NEW.arrival_entity IS NOT NULL AND NEW.arrival_entity IS DISTINCT FROM OLD.arrival_entity)
    THEN
        RAISE EXCEPTION 'desk ticket %: what was filed cannot change', OLD.key USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER desk_tickets_frozen BEFORE UPDATE ON desk_tickets
    FOR EACH ROW EXECUTE FUNCTION desk_tickets_frozen();

-- +goose Down
DROP TRIGGER desk_tickets_frozen ON desk_tickets;
DROP FUNCTION desk_tickets_frozen();
DROP INDEX desk_approvals_one_person;
DROP INDEX desk_approvals_holder;
ALTER TABLE desk_approvals DROP COLUMN due_days, DROP COLUMN holder;
ALTER TABLE desk_tickets DROP COLUMN arrival_entity, DROP COLUMN arrival_date, DROP COLUMN form_digest;
