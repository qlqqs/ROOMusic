-- 回退删除可重建的删除式搜索键。
DROP INDEX artist_search_names_compact_exact_idx;
DROP INDEX artist_search_names_compact_short_idx;
DROP INDEX artist_search_names_compact_trgm_idx;
ALTER TABLE artist_search_names
    DROP CONSTRAINT artist_search_names_compact_ck,
    DROP COLUMN compact_grams,
    DROP COLUMN compact_value;

DROP INDEX catalog_search_values_compact_exact_idx;
DROP INDEX catalog_search_values_compact_short_idx;
DROP INDEX catalog_search_values_compact_trgm_idx;
ALTER TABLE catalog_search_values
    DROP CONSTRAINT catalog_search_values_compact_ck,
    DROP COLUMN compact_grams,
    DROP COLUMN compact_value;
