-- 已删除的操作记录只能从清扫前的整库备份恢复。
DROP FUNCTION curation_prune_swept_operations(timestamptz);
