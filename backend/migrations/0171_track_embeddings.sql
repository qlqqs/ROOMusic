CREATE TABLE track_embeddings (
    track_id            UUID PRIMARY KEY REFERENCES tracks(id) ON DELETE CASCADE,
    model               TEXT NOT NULL,
    content_fingerprint TEXT,
    source_size         BIGINT,
    source_modified_at  TIMESTAMPTZ,
    cue_index_frames    INTEGER,
    cue_end_frames      INTEGER,
    status              TEXT NOT NULL CHECK (status IN ('done','failed')),
    embedding           BYTEA,
    failure_category    TEXT CHECK (failure_category IN
                          ('source_unavailable','source_changed','ffmpeg_exit','parse','timeout','embed_exit','embed_output')),
    attempts            SMALLINT NOT NULL DEFAULT 1 CHECK (attempts > 0),
    analyzed_at         TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT track_embeddings_status_ck CHECK (
        (status = 'done' AND embedding IS NOT NULL AND octet_length(embedding) = 2560 AND failure_category IS NULL) OR
        (status = 'failed' AND embedding IS NULL AND failure_category IS NOT NULL))
);
