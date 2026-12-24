-- +goose Up
-- Which account an address belongs to for the service desk (ADR 0074). The desk knows
-- people by their verified address, which an identity provider may give again to somebody
-- else: the first subject to present an address holds it, and another one presenting it has
-- none of the rights the address gives until a desk administrator confirms it. A subject
-- keeps a row for each address it presented, so that a former address stays its own.
CREATE TABLE desk_identities (
    sub           text        NOT NULL CHECK (char_length(sub) > 0),
    email         text        NOT NULL CHECK (email = lower(email) AND email <> ''),
    display_name  text,
    first_seen    timestamptz NOT NULL DEFAULT now(),
    last_seen     timestamptz NOT NULL DEFAULT now(),
    -- The subject that holds the address instead; none while this one does.
    conflict_with text,
    confirmed_by  text,
    PRIMARY KEY (sub, email)
);
CREATE UNIQUE INDEX desk_identities_holder ON desk_identities (email) WHERE conflict_with IS NULL;
COMMENT ON COLUMN desk_identities.display_name IS 'erasable';

-- Who already filed or decided holds their address, the earliest first: an address given
-- again before this migration does not pass to whoever signs in next.
INSERT INTO desk_identities (sub, email, first_seen, last_seen)
SELECT DISTINCT ON (email) actor, email, at, at
FROM (
    SELECT filed_by_actor AS actor, filed_by_email AS email, created_at AS at
    FROM desk_tickets WHERE filed_by_email IS NOT NULL
    UNION ALL
    SELECT decided_by_actor, decided_by_email, decided_at
    FROM desk_approvals WHERE decided_by_email IS NOT NULL
) seen
ORDER BY email, at;

-- +goose Down
DROP TABLE desk_identities;
