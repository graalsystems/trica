-- +goose Up
-- What the tasks and the visibility of the service desk add (ADR 0074): the groups that
-- watch each request type in the definitions in force. Like desk_group_members it is a copy
-- for the queries that decide who sees a ticket, replaced by each activation (its rows go
-- with the groups). A set activated before this migration has none until the next one.
CREATE TABLE desk_type_watchers (
    type_key   text NOT NULL,
    group_name text NOT NULL REFERENCES desk_groups (name) ON DELETE CASCADE,
    PRIMARY KEY (type_key, group_name)
);
CREATE INDEX desk_approvals_decider ON desk_approvals (decided_by_email) WHERE decided_by_email IS NOT NULL;

-- +goose Down
DROP INDEX desk_approvals_decider;
DROP TABLE desk_type_watchers;
