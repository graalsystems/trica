-- +goose Up
-- The hand-off of the service desk to a provider (ADR 0074): the outbox also carries the
-- requests an adapter delivers itself.
ALTER TABLE desk_outbox DROP CONSTRAINT desk_outbox_channel_check,
    ADD CONSTRAINT desk_outbox_channel_check CHECK (channel IN ('email', 'webhook', 'provider'));

-- +goose Down
DELETE FROM desk_outbox WHERE channel = 'provider';
ALTER TABLE desk_outbox DROP CONSTRAINT desk_outbox_channel_check,
    ADD CONSTRAINT desk_outbox_channel_check CHECK (channel IN ('email', 'webhook'));
