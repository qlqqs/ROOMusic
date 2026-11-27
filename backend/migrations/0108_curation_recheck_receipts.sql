CREATE TABLE curation_recheck_receipts (
    actor_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    request_key uuid NOT NULL,
    scope text NOT NULL,
    count integer NOT NULL DEFAULT 0,
    PRIMARY KEY (actor_id, request_key)
);
