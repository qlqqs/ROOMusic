-- 旧宿主也会解析已停用的插件记录，降级时把损坏记录改为待重新上传的有效占位清单。
UPDATE source_plugins
SET disabled_reason = 'hash_changed', capabilities = '[]'::jsonb,
    manifest = jsonb_build_object('id', id, 'name', id, 'author', '未知', 'version', '未知',
                                  'abi', 1, 'upstreams', '[]'::jsonb, 'keys', '[]'::jsonb)
WHERE disabled_reason = 'invalid_manifest';

ALTER TABLE source_plugins DROP CONSTRAINT source_plugins_disabled_reason_check;
ALTER TABLE source_plugins ADD CONSTRAINT source_plugins_disabled_reason_check
    CHECK (disabled_reason IN ('','hash_changed'));
