CREATE TABLE upload_batches (
    id uuid PRIMARY KEY,
    created_by uuid NOT NULL REFERENCES users(id),
    root_id uuid REFERENCES library_roots(id) ON DELETE SET NULL,
    root_path text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    status text NOT NULL DEFAULT 'uploading' CHECK (status IN ('uploading','finished','cancelled','interrupted')),
    scan_id uuid REFERENCES scan_runs(id) ON DELETE SET NULL,
    cleanup_pending boolean NOT NULL DEFAULT false
);
CREATE INDEX upload_batches_recent ON upload_batches(created_at DESC,id DESC);
CREATE INDEX upload_batches_stale ON upload_batches(updated_at) WHERE status='uploading';

CREATE TABLE upload_folders (
    id uuid PRIMARY KEY,
    batch_id uuid NOT NULL REFERENCES upload_batches(id) ON DELETE CASCADE,
    name text,
    position integer NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','uploading','done','cancelled','failed')),
    track_count integer NOT NULL CHECK (track_count >= 0),
    total_bytes bigint NOT NULL CHECK (total_bytes >= 0),
    UNIQUE NULLS NOT DISTINCT (batch_id,name),
    UNIQUE(batch_id,position)
);
CREATE TABLE upload_files (
    id uuid PRIMARY KEY,
    folder_id uuid NOT NULL REFERENCES upload_folders(id) ON DELETE CASCADE,
    relative_path text NOT NULL,
    is_audio boolean NOT NULL,
    size bigint NOT NULL CHECK (size >= 0),
    received bigint NOT NULL DEFAULT 0 CHECK (received BETWEEN 0 AND size),
    hash_state bytea,
    sha256 bytea,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','staged','same','skipped','published','failed','cancelled')),
    error text,
    UNIQUE(folder_id,relative_path)
);
