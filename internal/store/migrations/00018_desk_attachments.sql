-- +goose Up
-- What a request carries (ADR 0088): the documents of the service desk, beside the desk tables
-- (ADR 0074), never claims. A row is pending (no ticket) from its upload until the person who
-- uploaded it references it, then attached. The bytes are kept here; the sniffed type, the size and
-- the SHA-256 are the server's, never the client's.
CREATE TABLE desk_attachments (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id        uuid        REFERENCES desk_tickets (id),
    field_key        text,       -- the file field it answers; none for one added to a ticket
    name             text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 255),
    media_type       text        NOT NULL CHECK (media_type IN ('application/pdf', 'image/png', 'image/jpeg', 'text/plain; charset=utf-8')),
    size             integer     NOT NULL CHECK (size BETWEEN 1 AND 10485760),
    sha256           text        NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    content          bytea       NOT NULL CHECK (octet_length(content) = size),
    created_by_actor text        NOT NULL,
    created_by_email text        NOT NULL CHECK (created_by_email = lower(created_by_email)),
    created_by_name  text,
    created_at       timestamptz NOT NULL DEFAULT now(),
    attached_at      timestamptz,
    CHECK ((ticket_id IS NULL) = (attached_at IS NULL)),
    CHECK (ticket_id IS NOT NULL OR field_key IS NULL)
);
CREATE INDEX desk_attachments_ticket ON desk_attachments (ticket_id, attached_at) WHERE ticket_id IS NOT NULL;
CREATE INDEX desk_attachments_quota ON desk_attachments (created_by_email, created_at);
CREATE INDEX desk_attachments_pending ON desk_attachments (created_at) WHERE ticket_id IS NULL;

-- Nothing attached is deleted or changed; a pending upload may only be attached, or purged.
-- +goose StatementBegin
CREATE FUNCTION desk_attachments_frozen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.ticket_id IS NOT NULL THEN
            RAISE EXCEPTION 'desk attachment %: an attached file is never deleted', OLD.id USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN OLD;
    END IF;
    IF (NEW.id, NEW.name, NEW.media_type, NEW.size, NEW.sha256, NEW.content, NEW.created_by_actor, NEW.created_by_email)
        IS DISTINCT FROM (OLD.id, OLD.name, OLD.media_type, OLD.size, OLD.sha256, OLD.content, OLD.created_by_actor, OLD.created_by_email)
        OR (OLD.ticket_id IS NOT NULL AND NEW.ticket_id IS DISTINCT FROM OLD.ticket_id)
        OR (OLD.ticket_id IS NOT NULL AND NEW.field_key IS DISTINCT FROM OLD.field_key)
        OR (OLD.attached_at IS NOT NULL AND NEW.attached_at IS DISTINCT FROM OLD.attached_at)
    THEN
        RAISE EXCEPTION 'desk attachment %: what was uploaded cannot change', OLD.id USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER desk_attachments_frozen BEFORE UPDATE OR DELETE ON desk_attachments
    FOR EACH ROW EXECUTE FUNCTION desk_attachments_frozen();

-- +goose Down
DROP TRIGGER desk_attachments_frozen ON desk_attachments;
DROP FUNCTION desk_attachments_frozen();
DROP TABLE desk_attachments;
