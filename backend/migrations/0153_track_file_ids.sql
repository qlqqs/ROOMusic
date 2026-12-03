CREATE TABLE track_file_ids (
    track_id UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    key TEXT NOT NULL CHECK (octet_length(key) BETWEEN 1 AND 64),
    value TEXT NOT NULL CHECK (octet_length(value) BETWEEN 1 AND 256),
    ordinal INTEGER NOT NULL,
    PRIMARY KEY (track_id, key, value)
);
CREATE INDEX track_file_ids_value_idx ON track_file_ids (key, value);
