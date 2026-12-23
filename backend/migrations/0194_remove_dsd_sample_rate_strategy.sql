-- 采样率策略 dsd 已删除：它从未实现，播放一直按“不转换”处理，已存的改成 none，其余字段不动。
UPDATE playback_zones SET sample_rate = jsonb_set(sample_rate, '{strategy}', '"none"')
WHERE sample_rate->>'strategy' = 'dsd';
