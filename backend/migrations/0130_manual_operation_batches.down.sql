UPDATE operations SET batch_id=NULL WHERE batch_id IN (SELECT id FROM curation_batches WHERE tier='manual');
DELETE FROM curation_batches WHERE tier='manual';
ALTER TABLE curation_batches DROP CONSTRAINT curation_batches_tier_check;
ALTER TABLE curation_batches ADD CONSTRAINT curation_batches_tier_check CHECK (tier IN ('program', 'model'));
