DROP TABLE track_file_ids;

CREATE OR REPLACE FUNCTION curation_order_capabilities(declared jsonb) RETURNS text[]
LANGUAGE sql IMMUTABLE AS $$
    SELECT ARRAY(SELECT capability FROM (VALUES
        ('identification', declared ?| ARRAY['album_search','track_search']),
        ('cover_art', declared ? 'cover_art'), ('lyrics', declared ? 'lyrics'),
        ('artist_image', declared ? 'artist_image'), ('artist_bio', declared ? 'artist_bio')
    ) AS supported(capability, present) WHERE present);
$$;
