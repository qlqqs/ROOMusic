ALTER TABLE curation_settings
  ADD COLUMN correction_enabled boolean NOT NULL DEFAULT false,
  ADD COLUMN correction_paused  boolean NOT NULL DEFAULT false,
  ADD COLUMN judgement_enabled  boolean NOT NULL DEFAULT false,
  ADD COLUMN judgement_paused   boolean NOT NULL DEFAULT false;
-- 已有实例：自动整理启用过的保持开启，与升级前行为一致（D4）
UPDATE curation_settings SET correction_enabled=true, judgement_enabled=true WHERE enabled_at IS NOT NULL;
