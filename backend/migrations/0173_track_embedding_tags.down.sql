ALTER TABLE track_embeddings
    DROP CONSTRAINT track_embeddings_tags_ck,
    DROP COLUMN tags_version,
    DROP COLUMN tags;
