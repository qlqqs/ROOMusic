ALTER TABLE playback_group_members DROP COLUMN sonos_confirmed;

-- 保留区回到 UPnP；若原 UPnP 区被归档，用已关联的 AirPlay 键恢复其队列。
UPDATE playback_devices d SET external_id=a.airplay_key, kind='airplay'
FROM sonos_device_aliases a, playback_zones z
WHERE z.device_id=d.id AND z.archived AND d.external_id=a.upnp_key AND a.airplay_key IS NOT NULL
  AND EXISTS (SELECT FROM playback_devices kept WHERE kept.user_id=d.user_id AND kept.external_id=a.sonos_key);

UPDATE playback_devices d SET external_id=a.upnp_key, kind='upnp'
FROM sonos_device_aliases a WHERE d.external_id=a.sonos_key;

-- 旧授权按来源恢复；合并期间撤销的授权不复活，新加的授权交给 UPnP。
DELETE FROM upnp_device_grants g USING sonos_device_aliases a
WHERE g.udn IN (a.upnp_key,a.airplay_key,'uuid:' || substr(a.sonos_key,7))
  AND NOT EXISTS (SELECT FROM upnp_device_grants active WHERE active.udn=a.sonos_key AND active.user_id=g.user_id);

INSERT INTO upnp_device_grants(udn,user_id)
SELECT a.upnp_key,g.user_id FROM upnp_device_grants g JOIN sonos_device_aliases a ON a.sonos_key=g.udn
WHERE NOT EXISTS (SELECT FROM upnp_device_grants old
    WHERE old.user_id=g.user_id AND old.udn IN (a.upnp_key,a.airplay_key,'uuid:' || substr(a.sonos_key,7)))
ON CONFLICT DO NOTHING;
DELETE FROM upnp_device_grants g USING sonos_device_aliases a WHERE g.udn=a.sonos_key;

DROP TABLE sonos_device_aliases;
ALTER TABLE playback_zones DROP COLUMN archived;
ALTER TABLE playback_devices
    DROP CONSTRAINT playback_devices_kind_check,
    DROP CONSTRAINT playback_devices_lan_settings_check,
    ADD CONSTRAINT playback_devices_kind_check CHECK (kind IN ('browser','native','upnp','cast','airplay','slimproto','subsonic')),
    ADD CONSTRAINT playback_devices_lan_settings_check CHECK (
        (kind IN ('upnp','cast','airplay') AND external_id IS NOT NULL AND external_id <> '' AND
         max_sample_rate IS NOT NULL AND max_sample_rate IN (44100,48000,96000,192000))
        OR (kind = 'slimproto' AND external_id IS NOT NULL AND external_id <> '' AND
            max_sample_rate IS NOT NULL AND max_sample_rate BETWEEN 1 AND 768000)
        OR (kind NOT IN ('upnp','cast','airplay','slimproto') AND external_id IS NULL AND max_sample_rate IS NULL)
    );
