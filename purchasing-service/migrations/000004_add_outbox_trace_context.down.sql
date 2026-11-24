ALTER TABLE outbox
    DROP COLUMN request_id,
    DROP COLUMN traceparent;
