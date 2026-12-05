CREATE TABLE update_check (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    enabled boolean NOT NULL DEFAULT true,
    latest_version text,
    release_url text,
    last_attempt_at timestamptz,
    last_success_at timestamptz,
    last_error text
);

INSERT INTO update_check DEFAULT VALUES;
