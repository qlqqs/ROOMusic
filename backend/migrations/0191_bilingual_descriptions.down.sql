-- 手动层和外部层各自为每个对象保留一行。手动层优先中文，外部层优先等级，同级取中文。
DELETE FROM release_manual_descriptions en USING release_manual_descriptions zh
 WHERE en.release_id=zh.release_id AND en.lang='en' AND zh.lang='zh';
DELETE FROM release_external_descriptions e USING (
    SELECT DISTINCT ON (release_id) release_id, lang
    FROM release_external_descriptions
    ORDER BY release_id, CASE WHEN source='web_search' THEN 1 WHEN source LIKE 'plugin:%' THEN 2 ELSE 3 END DESC,
             (lang='zh') DESC
) keep WHERE e.release_id=keep.release_id AND e.lang<>keep.lang;

ALTER TABLE release_external_descriptions
  DROP CONSTRAINT release_external_descriptions_pkey,
  ADD PRIMARY KEY (release_id);
ALTER TABLE release_manual_descriptions
  DROP CONSTRAINT release_manual_descriptions_pkey,
  ADD PRIMARY KEY (release_id);

DELETE FROM artist_manual_bios en USING artist_manual_bios zh
 WHERE en.artist_id=zh.artist_id AND en.lang='en' AND zh.lang='zh';
DELETE FROM artist_external_bios e USING (
    SELECT DISTINCT ON (artist_id) artist_id, lang
    FROM artist_external_bios
    ORDER BY artist_id, CASE WHEN source='web_search' THEN 1 WHEN source LIKE 'plugin:%' THEN 2 ELSE 3 END DESC,
             (lang='zh') DESC
) keep WHERE e.artist_id=keep.artist_id AND e.lang<>keep.lang;

ALTER TABLE artist_external_bios
  DROP CONSTRAINT artist_external_bios_pkey,
  ADD PRIMARY KEY (artist_id);
ALTER TABLE artist_manual_bios
  DROP CONSTRAINT artist_manual_bios_pkey,
  ADD PRIMARY KEY (artist_id);
