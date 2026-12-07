CREATE TABLE library_directory_states (
    root_id uuid NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
    directory text NOT NULL,
    signature text CHECK (signature ~ '^[0-9a-f]{64}:[0-9a-f]{64}$'),
    versions_digest text NOT NULL,
    scan_run_id uuid NOT NULL,
    PRIMARY KEY (root_id, directory)
);
