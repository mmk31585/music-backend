-- +goose Up
-- +goose StatementBegin

ALTER TABLE genres ADD COLUMN IF NOT EXISTS name_fa TEXT;
ALTER TABLE genres ADD COLUMN IF NOT EXISTS is_onboarding BOOLEAN NOT NULL DEFAULT FALSE;

-- Ensure all 12 canonical genres exist with English name, slug, Persian name_fa, and is_onboarding = TRUE.
INSERT INTO genres (id, name, slug, name_fa, is_onboarding)
VALUES
    (gen_random_uuid(), 'Pop',                 'pop',          'پاپ',                TRUE),
    (gen_random_uuid(), 'Hip-Hop & Rap',       'hip-hop',      'رپ و هیپ‌هاپ',       TRUE),
    (gen_random_uuid(), 'Traditional',         'traditional',  'سنتی و اصیل',        TRUE),
    (gen_random_uuid(), 'Rock',                'rock',         'راک',                TRUE),
    (gen_random_uuid(), 'Alternative & Indie', 'indie',        'آلترناتیو و ایندی',  TRUE),
    (gen_random_uuid(), 'Electronic',          'electronic',   'الکترونیک',          TRUE),
    (gen_random_uuid(), 'R&B & Soul',          'rnb',          'آر اند بی و سول',    TRUE),
    (gen_random_uuid(), 'Instrumental',        'instrumental', 'بی‌کلام',             TRUE),
    (gen_random_uuid(), 'Lo-Fi & Chill',       'lofi',         'لو-فای و آرام',      TRUE),
    (gen_random_uuid(), 'Folk & Fusion',       'folk',         'محلی و تلفیقی',      TRUE),
    (gen_random_uuid(), 'Jazz & Blues',        'jazz',         'جاز و بلوز',         TRUE),
    (gen_random_uuid(), 'Latin & Reggae',      'latin',        'لاتین و رگی',        TRUE)
ON CONFLICT (slug) DO UPDATE SET
    name          = EXCLUDED.name,
    name_fa       = EXCLUDED.name_fa,
    is_onboarding = TRUE;

-- Ensure all non-canonical genres are hidden from onboarding.
UPDATE genres
SET is_onboarding = FALSE
WHERE slug NOT IN (
    'pop', 'hip-hop', 'traditional', 'rock', 'indie', 'electronic',
    'rnb', 'instrumental', 'lofi', 'folk', 'jazz', 'latin'
);

-- Remap duplicate/compound genres in track_genres to their canonical slug, then remove duplicates.
DO $$
DECLARE
    mapping RECORD;
    target_id UUID;
BEGIN
    FOR mapping IN
        SELECT * FROM (VALUES
            -- Hip-Hop & Rap
            ('rap',                        'hip-hop'),
            ('hip-hop-rap',                'hip-hop'),
            ('rap-hip-hop',                'hip-hop'),
            ('hip-hop-pop',                'hip-hop'),
            ('hip-hop-r-b',                'hip-hop'),
            ('pop-rap',                    'hip-hop'),
            -- Pop
            ('pop-international-pop',      'pop'),
            ('pop-r-b',                    'pop'),
            ('pop-rock',                   'pop'),
            ('synth-pop',                  'pop'),
            -- Alternative & Indie
            ('alternative',                'indie'),
            ('alternative-pop',            'indie'),
            ('alternative-indie-pop-folk', 'indie'),
            -- Rock
            ('alternative-rock',           'rock'),
            ('metal',                      'rock'),
            -- Electronic
            ('electro',                    'electronic'),
            ('dance',                      'electronic'),
            -- R&B & Soul
            ('soul',                       'rnb'),
            ('funk',                       'rnb'),
            -- Instrumental
            ('classical',                  'instrumental'),
            ('new-age',                    'instrumental'),
            -- Lo-Fi & Chill
            ('ambient',                    'lofi'),
            -- Folk & Fusion
            ('fusion',                     'folk'),
            -- Jazz & Blues
            ('blues',                      'jazz'),
            -- Latin & Reggae
            ('reggae',                     'latin'),
            ('country',                    'latin')
        ) AS m(old_slug, new_slug)
    LOOP
        SELECT id INTO target_id FROM genres WHERE slug = mapping.new_slug LIMIT 1;
        IF target_id IS NOT NULL THEN
            INSERT INTO track_genres (track_id, genre_id)
            SELECT tg.track_id, target_id
            FROM track_genres tg
            JOIN genres g ON g.id = tg.genre_id
            WHERE g.slug = mapping.old_slug
            ON CONFLICT DO NOTHING;

            DELETE FROM track_genres
            WHERE genre_id IN (SELECT id FROM genres WHERE slug = mapping.old_slug);

            DELETE FROM genres
            WHERE slug = mapping.old_slug AND id <> target_id;
        END IF;
    END LOOP;
END $$;

-- Remove junk / spam metadata genres (e.g. website names and bare "Music").
DELETE FROM track_genres
WHERE genre_id IN (
    SELECT id FROM genres
    WHERE LOWER(name) IN ('music', 'audio', 'song', 'songs', 'track', 'mp3', 'unknown', 'other', 'misc')
       OR LOWER(name) LIKE '%.com%'
       OR LOWER(name) LIKE '%.ir%'
       OR LOWER(name) LIKE '%.net%'
       OR LOWER(name) LIKE '%.org%'
       OR LOWER(slug) LIKE '%solahang%'
       OR LOWER(slug) LIKE '%radiojavan%'
);

DELETE FROM genres
WHERE LOWER(name) IN ('music', 'audio', 'song', 'songs', 'track', 'mp3', 'unknown', 'other', 'misc')
   OR LOWER(name) LIKE '%.com%'
   OR LOWER(name) LIKE '%.ir%'
   OR LOWER(name) LIKE '%.net%'
   OR LOWER(name) LIKE '%.org%'
   OR LOWER(slug) LIKE '%solahang%'
   OR LOWER(slug) LIKE '%radiojavan%';

CREATE INDEX IF NOT EXISTS idx_genres_is_onboarding ON genres (is_onboarding) WHERE is_onboarding = TRUE;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS idx_genres_is_onboarding;
ALTER TABLE genres DROP COLUMN IF EXISTS is_onboarding;
ALTER TABLE genres DROP COLUMN IF EXISTS name_fa;

-- +goose StatementEnd
