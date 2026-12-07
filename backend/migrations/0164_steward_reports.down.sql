DROP TABLE steward_reports;
UPDATE steward_conversations SET kind='chat' WHERE kind='diagnosis';
ALTER TABLE steward_conversations DROP CONSTRAINT steward_conversations_kind_check,
    ADD CONSTRAINT steward_conversations_kind_check CHECK (kind IN ('chat','curation'));
