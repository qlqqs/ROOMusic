ALTER TABLE release_external_descriptions
  DROP CONSTRAINT release_external_descriptions_pkey,
  ADD PRIMARY KEY (release_id, lang);
ALTER TABLE release_manual_descriptions
  DROP CONSTRAINT release_manual_descriptions_pkey,
  ADD PRIMARY KEY (release_id, lang);
ALTER TABLE artist_external_bios
  DROP CONSTRAINT artist_external_bios_pkey,
  ADD PRIMARY KEY (artist_id, lang);
ALTER TABLE artist_manual_bios
  DROP CONSTRAINT artist_manual_bios_pkey,
  ADD PRIMARY KEY (artist_id, lang);
