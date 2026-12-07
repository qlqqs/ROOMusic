CREATE TABLE client_diagnostic_pages (
    page_id text PRIMARY KEY CHECK (page_id ~ '^page-[0-9a-f]{16}$'),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    frontend_build text NOT NULL,
    backend_version text NOT NULL,
    user_agent text NOT NULL,
    origin text NOT NULL,
    origin_trusted boolean NOT NULL,
    environment jsonb NOT NULL CHECK (jsonb_typeof(environment) = 'object'),
    UNIQUE (page_id, user_id)
);

CREATE TABLE client_diagnostic_events (
    id bigserial PRIMARY KEY,
    page_id text NOT NULL,
    user_id uuid NOT NULL,
    occurred_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    kind text NOT NULL CHECK (kind IN (
        'request', 'request_summary', 'stream', 'error', 'console', 'resource',
        'media', 'action', 'notice', 'environment', 'dropped'
    )),
    route varchar(512) NOT NULL,
    request_id text,
    status integer,
    data jsonb NOT NULL CHECK (jsonb_typeof(data) = 'object'),
    FOREIGN KEY (page_id, user_id)
        REFERENCES client_diagnostic_pages(page_id, user_id) ON DELETE CASCADE
);
CREATE INDEX client_diagnostic_events_user_occurred_idx
    ON client_diagnostic_events (user_id, occurred_at);
CREATE INDEX client_diagnostic_events_user_received_idx
    ON client_diagnostic_events (user_id, received_at);
CREATE INDEX client_diagnostic_events_page_occurred_idx
    ON client_diagnostic_events (page_id, occurred_at DESC, id DESC);
CREATE INDEX client_diagnostic_events_kind_occurred_idx
    ON client_diagnostic_events (kind, occurred_at);
CREATE INDEX client_diagnostic_events_request_idx
    ON client_diagnostic_events USING hash (request_id);

-- 审计记录独立保留，页面过期或对话删除后仍能按原编号查询。
CREATE TABLE client_diagnostic_probes (
    id uuid PRIMARY KEY,
    page_id text NOT NULL CHECK (page_id ~ '^page-[0-9a-f]{16}$'),
    page_user_id uuid NOT NULL,
    requested_by uuid NOT NULL,
    conversation_id uuid,
    checks text[] NOT NULL,
    status text NOT NULL CHECK (status IN ('pending', 'completed', 'timeout', 'failed')),
    requested_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    error text,
    CHECK ((status = 'pending') = (completed_at IS NULL))
);
