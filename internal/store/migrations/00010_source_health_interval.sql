-- +goose Up
-- How often a source says it runs, and the bound of one run, as declared on its
-- last health record (ADR 0026): the server does not read the targets file of a
-- remote collector, and cannot call one of its targets silent without them.
-- Zero is "not declared".
ALTER TABLE source_health
	ADD COLUMN interval_ms bigint NOT NULL DEFAULT 0,
	ADD COLUMN timeout_ms bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE source_health
	DROP COLUMN interval_ms,
	DROP COLUMN timeout_ms;
