CREATE TABLE track_file_ids (
    track_id UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    key TEXT NOT NULL CHECK (octet_length(key) BETWEEN 1 AND 64),
    value TEXT NOT NULL CHECK (octet_length(value) BETWEEN 1 AND 256),
    ordinal INTEGER NOT NULL,
    PRIMARY KEY (track_id, key, value)
);
CREATE INDEX track_file_ids_value_idx ON track_file_ids (key, value);

CREATE OR REPLACE FUNCTION curation_order_capabilities(declared jsonb) RETURNS text[]
LANGUAGE sql IMMUTABLE AS $$
    SELECT ARRAY(SELECT capability FROM (VALUES
        ('identification', declared ?| ARRAY['album_search','track_search','file_id_lookup']),
        ('cover_art', declared ? 'cover_art'), ('lyrics', declared ? 'lyrics'),
        ('artist_image', declared ? 'artist_image'), ('artist_bio', declared ? 'artist_bio')
    ) AS supported(capability, present) WHERE present);
$$;
