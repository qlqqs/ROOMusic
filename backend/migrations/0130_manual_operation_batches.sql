ALTER TABLE curation_batches DROP CONSTRAINT curation_batches_tier_check;
ALTER TABLE curation_batches ADD CONSTRAINT curation_batches_tier_check CHECK (tier IN ('program', 'model', 'manual'));
