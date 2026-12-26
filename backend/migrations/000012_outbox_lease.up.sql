BEGIN;

ALTER TABLE outbox_event ADD COLUMN lease_id uuid;

COMMIT;
