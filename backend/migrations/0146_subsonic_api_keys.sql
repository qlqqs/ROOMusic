CREATE TABLE subsonic_api_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
    digest bytea NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
    ciphertext bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
CREATE INDEX subsonic_api_keys_owner ON subsonic_api_keys(user_id, created_at DESC, id);
