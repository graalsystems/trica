-- +goose Up
-- The heartbeat of an observed object (last_seen, moved forward at every run)
-- was never a heap-only update: last_seen was the key of a partial index, so each
-- one rewrote the row in all seven indexes of objects, three of them GIN
-- (trigram, tsvector, jsonb). Measured on build on 2026-12-16: 1.77 M of those
-- updates in 36 h, 16 GB of WAL for 1,980 HOT updates, on a 2 GB database.
--
-- The index served the absence sweep only (observed AND status = 'active' AND
-- last_seen < cutoff). It is 544 kB; the sweep reads the whole table anyway
-- (a few hundred thousand rows) and runs rarely, so a scan costs less than the
-- WAL the index forced. Without it, last_seen, first_seen and observed are no
-- longer indexed columns and the update stays in the page, provided the page
-- has room: hence the fillfactor.
DROP INDEX IF EXISTS objects_last_seen;
ALTER TABLE objects SET (fillfactor = 80);

-- +goose Down
ALTER TABLE objects RESET (fillfactor);
CREATE INDEX IF NOT EXISTS objects_last_seen ON objects (last_seen) WHERE observed AND status = 'active';
