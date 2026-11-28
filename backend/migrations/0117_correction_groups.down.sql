-- 归组及其前态保存在通用治理记录中，降级后仍可按原操作撤销。
DROP FUNCTION catalog_correction_group_title(uuid);
DROP VIEW curation_owned_group_joins;
DROP INDEX correction_group_operations;
DROP INDEX correction_group_values;
DROP VIEW curation_release_group_keys;
