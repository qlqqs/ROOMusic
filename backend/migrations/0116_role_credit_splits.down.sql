DELETE FROM local_credit_parts WHERE role IN ('lyricist','composer','arranger','conductor','performer','producer');
DELETE FROM curation_suppressions WHERE subject IN ('credit_parts_lyricist','credit_parts_composer','credit_parts_arranger','credit_parts_conductor','credit_parts_performer','credit_parts_producer');
DELETE FROM curation_correction_values WHERE field IN ('lyricist','composer','arranger','conductor','performer','producer');
ALTER TABLE curation_correction_values DROP CONSTRAINT curation_correction_values_field_check;
ALTER TABLE curation_correction_values ADD CONSTRAINT curation_correction_values_field_check
 CHECK (field IN ('album','album_artist','year','edition','catalog_number','barcode','title','artist','album_type','region','medium','alias','group'));
