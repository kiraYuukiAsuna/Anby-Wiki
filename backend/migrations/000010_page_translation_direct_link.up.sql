BEGIN;

ALTER TABLE page_translation
    ALTER COLUMN event_id DROP NOT NULL;

ALTER TABLE page_translation
    ADD CONSTRAINT page_translation_event_or_done_check
    CHECK (
        (status = 'done' AND target_page_id IS NOT NULL)
        OR event_id IS NOT NULL
    );

COMMIT;
