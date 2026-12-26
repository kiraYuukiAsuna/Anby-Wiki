BEGIN;

ALTER TABLE dataset_view DROP CONSTRAINT dataset_view_view_type_check;
ALTER TABLE dataset_view ADD CONSTRAINT dataset_view_view_type_check
    CHECK (view_type IN ('table', 'cards', 'chart', 'board', 'timeline', 'calendar',
                         'list', 'gallery', 'form', 'dashboard'));

-- Refuse ambiguous records instead of silently choosing one representation.
DO $$
BEGIN
    IF EXISTS (SELECT FROM dataset_view WHERE
        (jsonb_typeof(config_json->'sort') = 'object' AND config_json ? 'sorts') OR
        (jsonb_typeof(config_json->'group_by') = 'string' AND config_json->>'group_by' <> '' AND config_json ? 'groups') OR
        (jsonb_typeof(config_json->'view_mode') = 'string' AND config_json->>'view_mode' <> '' AND (
            view_type = config_json->>'view_mode' OR
            (view_type = 'cards' AND config_json->>'view_mode' = 'gallery') OR
            (view_type = 'table' AND config_json->>'view_mode' IN
                ('board', 'timeline', 'calendar', 'list', 'form', 'dashboard'))
        ) IS NOT TRUE)) THEN
        RAISE EXCEPTION 'ambiguous dataset_view configuration';
    END IF;
END $$;

UPDATE dataset_view
SET view_type = CASE
        WHEN jsonb_typeof(config_json->'view_mode') = 'string' AND config_json->>'view_mode' <> ''
        THEN config_json->>'view_mode'
        ELSE view_type
    END,
    config_json = (config_json - 'view_mode' - 'sort' - 'group_by')
        || CASE WHEN jsonb_typeof(config_json->'sort') = 'object'
                THEN jsonb_build_object('sorts', jsonb_build_array(config_json->'sort'))
                ELSE '{}'::jsonb END
        || CASE WHEN jsonb_typeof(config_json->'group_by') = 'string' AND config_json->>'group_by' <> ''
                THEN jsonb_build_object('groups', jsonb_build_array(jsonb_build_object(
                    'field', config_json->>'group_by', 'display', 'expanded', 'sort_direction', 'asc')))
                ELSE '{}'::jsonb END
WHERE config_json ?| ARRAY['view_mode', 'sort', 'group_by'];

ALTER TABLE dataset_view ADD CONSTRAINT dataset_view_config_keys_check
    CHECK (NOT (config_json ?| ARRAY['view_mode', 'sort', 'group_by']));

COMMIT;
