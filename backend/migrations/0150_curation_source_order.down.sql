DROP TRIGGER curation_plugin_order_change ON source_plugins;
DROP FUNCTION curation_version_plugin_orders();
DROP FUNCTION catalog_mark_external_order_refresh();
DROP TABLE catalog_external_order_refresh;
DROP VIEW curation_identification_order;
DROP VIEW curation_plugin_order_sources;
DROP FUNCTION curation_order_capabilities(jsonb);
DROP TABLE curation_source_order;
DROP TABLE curation_source_order_versions;
