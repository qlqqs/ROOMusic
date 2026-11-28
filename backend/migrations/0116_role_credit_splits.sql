ALTER TABLE curation_correction_values DROP CONSTRAINT curation_correction_values_field_check;
ALTER TABLE curation_correction_values ADD CONSTRAINT curation_correction_values_field_check
 CHECK (field IN ('album','album_artist','year','edition','catalog_number','barcode','title','artist','album_type','region','medium','alias','group',
                  'lyricist','composer','arranger','conductor','performer','producer'));
