ALTER TABLE steward_user_settings DROP COLUMN reasoning_effort;

ALTER TABLE curation_settings ALTER COLUMN max_request_tokens SET DEFAULT 128000;
UPDATE curation_settings SET max_request_tokens = 128000 WHERE max_request_tokens = 272000;
