package zones

import (
	"context"
	"time"
)

// DeviceUsage 以最后在线时间计算近期输出端。多个成员使用同一局域网设备只计一次。
func (s *Service) DeviceUsage(ctx context.Context, since time.Time) (browser, upnp, cast, airplay int, dsp bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE kind='browser'),
        count(DISTINCT external_id) FILTER (WHERE kind IN ('upnp','sonos')),
        count(DISTINCT external_id) FILTER (WHERE kind='cast'),
        count(DISTINCT external_id) FILTER (WHERE kind='airplay'),
        EXISTS (SELECT 1 FROM playback_zones WHERE NOT archived AND (peq @> '{"enabled":true}' OR convolution @> '{"enabled":true}'))
        FROM playback_devices d WHERE last_seen_at >= $1 AND NOT EXISTS (SELECT FROM playback_zones z WHERE z.device_id=d.id AND z.archived)`, since).Scan(&browser, &upnp, &cast, &airplay, &dsp)
	return
}
