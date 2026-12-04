CREATE OR REPLACE VIEW curation_identification_order AS
SELECT 'musicbrainz' AS source, 0::bigint AS priority
UNION ALL
SELECT p.source, row_number() OVER (ORDER BY o.position NULLS LAST, p.installed_at, p.source)
FROM curation_plugin_order_sources p
LEFT JOIN curation_source_order o USING (capability, source)
WHERE p.capability='identification';

SELECT catalog_mark_external_order_refresh();
