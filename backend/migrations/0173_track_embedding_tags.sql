ALTER TABLE track_embeddings
    ADD COLUMN tags BYTEA,
    ADD COLUMN tags_version SMALLINT,
    ADD CONSTRAINT track_embeddings_tags_ck CHECK (
        (status <> 'done' OR tags_version IS NULL OR (tags IS NOT NULL AND octet_length(tags) = 1010))
        AND (status <> 'failed' OR tags IS NULL)
    );
