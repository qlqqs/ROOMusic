CREATE OR REPLACE VIEW curation_identification_order AS
SELECT s.source, row_number() OVER (
    ORDER BY o.position NULLS LAST, s.builtin DESC, s.installed_at, s.source
) - 1 AS priority
FROM (
    SELECT 'musicbrainz' AS source, true AS builtin, NULL::timestamptz AS installed_at
    UNION ALL
    SELECT source, false, installed_at FROM curation_plugin_order_sources WHERE capability='identification'
) s
LEFT JOIN curation_source_order o ON o.capability='identification' AND o.source=s.source;
