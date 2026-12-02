BEGIN;

INSERT INTO property
    (id, property_key, name, value_type, is_multivalued, subject_type_id, target_type_id)
VALUES
    ('00000000-0000-7000-8000-000000000415', 'affiliated_with',
     '所属组织', 'entity', true,
     NULL,
     '00000000-0000-7000-8000-000000000302'),
    ('00000000-0000-7000-8000-000000000416', 'founder',
     '创始人', 'entity', true,
     NULL, NULL),
    ('00000000-0000-7000-8000-000000000417', 'creator',
     '创作者', 'entity', true,
     NULL, NULL),
    ('00000000-0000-7000-8000-000000000418', 'inception_date',
     '创立或发生日期', 'date', false,
     NULL, NULL),
    ('00000000-0000-7000-8000-000000000419', 'role_or_occupation',
     '身份或职业', 'string', true,
     NULL, NULL),
    ('00000000-0000-7000-8000-000000000420', 'programming_language',
     '编程语言', 'string', true,
     '00000000-0000-7000-8000-000000000310', NULL),
    ('00000000-0000-7000-8000-000000000421', 'license',
     '许可证', 'string', true,
     NULL, NULL),
    ('00000000-0000-7000-8000-000000000422', 'version',
     '版本', 'string', false,
     NULL, NULL),
    ('00000000-0000-7000-8000-000000000423', 'platform',
     '运行平台', 'string', true,
     NULL, NULL),
    ('00000000-0000-7000-8000-000000000424', 'depends_on',
     '依赖于', 'entity', true,
     NULL, NULL),
    ('00000000-0000-7000-8000-000000000425', 'participant',
     '参与方', 'entity', true,
     '00000000-0000-7000-8000-000000000306', NULL),
    ('00000000-0000-7000-8000-000000000426', 'official_url',
     '官方网址', 'string', false,
     NULL, NULL)
ON CONFLICT (id) DO NOTHING;

COMMIT;
