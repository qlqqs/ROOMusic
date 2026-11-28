DROP VIEW release_effective;
ALTER VIEW release_governed_values RENAME TO release_effective;
DROP VIEW catalog_model_display_values;
ALTER TABLE curation_correction_values DROP COLUMN display_value;
