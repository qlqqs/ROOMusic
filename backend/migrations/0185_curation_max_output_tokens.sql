ALTER TABLE curation_settings
  ADD COLUMN max_output_tokens bigint CHECK (max_output_tokens BETWEEN 1 AND 1000000000000);
