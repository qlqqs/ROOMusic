ALTER TABLE steward_conversations DROP CONSTRAINT steward_conversations_kind_check,
    ADD CONSTRAINT steward_conversations_kind_check CHECK (kind IN ('chat','curation','diagnosis'));

CREATE TABLE steward_reports (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id uuid REFERENCES steward_conversations(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    closed_at timestamptz,
    rechecked_at timestamptz,
    opened_on_github_at timestamptz,
    origin text NOT NULL CHECK (origin IN ('chat','background')),
    signature text,
    app_version text NOT NULL,
    state text NOT NULL CHECK (state IN ('investigating','ready','closed')),
    verdict text CHECK (verdict IN ('bug','environment','undetermined')),
    report jsonb,
    CHECK ((origin='background') = (signature IS NOT NULL)),
    CHECK ((state='closed') = (closed_at IS NOT NULL)),
    CHECK ((state='investigating' AND verdict IS NULL AND report IS NULL) OR
           (state<>'investigating' AND verdict IS NOT NULL AND report IS NOT NULL)),
    UNIQUE (app_version,signature)
);
CREATE INDEX steward_reports_background_created ON steward_reports(created_at) WHERE origin='background';
CREATE UNIQUE INDEX steward_reports_investigation ON steward_reports(conversation_id) WHERE origin='background';
