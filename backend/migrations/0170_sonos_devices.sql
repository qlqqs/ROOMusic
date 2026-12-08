ALTER TABLE playback_devices
    DROP CONSTRAINT playback_devices_kind_check,
    DROP CONSTRAINT playback_devices_lan_settings_check,
    ADD CONSTRAINT playback_devices_kind_check CHECK (kind IN ('browser','native','upnp','cast','airplay','sonos','slimproto','subsonic')),
    ADD CONSTRAINT playback_devices_lan_settings_check CHECK (
        (kind IN ('upnp','cast','airplay','sonos') AND external_id IS NOT NULL AND external_id <> '' AND
         max_sample_rate IS NOT NULL AND max_sample_rate IN (44100,48000,96000,192000))
        OR (kind = 'slimproto' AND external_id IS NOT NULL AND external_id <> '' AND
            max_sample_rate IS NOT NULL AND max_sample_rate BETWEEN 1 AND 768000)
        OR (kind NOT IN ('upnp','cast','airplay','sonos','slimproto') AND external_id IS NULL AND max_sample_rate IS NULL)
    );

ALTER TABLE playback_zones ADD COLUMN archived boolean NOT NULL DEFAULT false;

CREATE TABLE sonos_device_aliases (
    sonos_key text PRIMARY KEY,
    upnp_key text NOT NULL UNIQUE,
    airplay_key text UNIQUE,
    device_info jsonb NOT NULL,
    household text NOT NULL,
    hidden boolean NOT NULL,
    airplay_info jsonb
);

ALTER TABLE playback_group_members ADD COLUMN sonos_confirmed boolean NOT NULL DEFAULT false;
