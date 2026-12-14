-- Transactional outbox: a publish site inserts its event in the same transaction as its state change.
CREATE TABLE outbox (
    id           UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    account_id   UUID NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    topic        TEXT NOT NULL,
    key          TEXT NOT NULL,
    type         TEXT NOT NULL,
    payload      JSONB NOT NULL,
    headers      JSONB NOT NULL DEFAULT '{}'::jsonb,
    attempts     INTEGER NOT NULL DEFAULT 0,
    last_error   TEXT,
    claimed_at   TIMESTAMPTZ,
    claimed_by   UUID,
    published_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    trace_id     TEXT NOT NULL,
    CONSTRAINT outbox_trace_id_check CHECK (trace_id ~ '^[0-9a-f]{32}$')
);

CREATE INDEX idx_outbox_created_unpublished ON outbox USING btree (created_at) WHERE (published_at IS NULL);
CREATE INDEX idx_outbox_topic_key_unpublished ON outbox USING btree (topic, key, created_at, id) WHERE (published_at IS NULL);
