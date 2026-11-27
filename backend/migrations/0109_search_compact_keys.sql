-- 删除式搜索键仅在与分隔式及原键不同时写入，由搜索和艺人投影回填。
ALTER TABLE catalog_search_values
    ADD COLUMN compact_value TEXT CHECK (compact_value IS NULL OR octet_length(compact_value) BETWEEN 1 AND 65536),
    ADD COLUMN compact_grams TEXT[],
    ADD CONSTRAINT catalog_search_values_compact_ck CHECK ((compact_value IS NULL) = (compact_grams IS NULL));

CREATE INDEX catalog_search_values_compact_trgm_idx ON catalog_search_values USING gin(compact_value public.gin_trgm_ops) WHERE compact_value IS NOT NULL;
CREATE INDEX catalog_search_values_compact_short_idx ON catalog_search_values USING gin(compact_grams) WHERE compact_grams IS NOT NULL;
CREATE INDEX catalog_search_values_compact_exact_idx ON catalog_search_values(md5(compact_value)) WHERE compact_value IS NOT NULL;

ALTER TABLE artist_search_names
    ADD COLUMN compact_value TEXT CHECK (compact_value IS NULL OR octet_length(compact_value) BETWEEN 1 AND 65536),
    ADD COLUMN compact_grams TEXT[],
    ADD CONSTRAINT artist_search_names_compact_ck CHECK ((compact_value IS NULL) = (compact_grams IS NULL));

CREATE INDEX artist_search_names_compact_trgm_idx ON artist_search_names USING gin(compact_value public.gin_trgm_ops) WHERE compact_value IS NOT NULL;
CREATE INDEX artist_search_names_compact_short_idx ON artist_search_names USING gin(compact_grams) WHERE compact_grams IS NOT NULL;
CREATE INDEX artist_search_names_compact_exact_idx ON artist_search_names(md5(compact_value)) WHERE compact_value IS NOT NULL;
