package zones

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

func (s *Service) RegisterDevice(ctx context.Context, userID string, input RegisterDeviceInput) (RegisterDeviceResult, error) {
	input.Name = strings.TrimSpace(input.Name)
	if !validName(input.Name) || (input.Kind != "browser" && input.Kind != "native") || !finite(input.Volume) || input.Volume < 0 || input.Volume > 1 {
		return RegisterDeviceResult{}, ErrInvalidInput
	}
	if err := validateSettings(input.Settings); err != nil {
		return RegisterDeviceResult{}, err
	}
	u, err := s.user(ctx, userID)
	if err != nil {
		return RegisterDeviceResult{}, err
	}
	userID = strings.ToLower(userID)
	u.mu.Lock()
	defer u.mu.Unlock()
	names := map[string]bool{}
	for _, z := range u.order {
		z.mu.Lock()
		names[z.device.Name] = true
		z.mu.Unlock()
	}
	name := input.Name
	for n := 2; names[name]; n++ {
		suffix := fmt.Sprintf(" %d", n)
		runes := []rune(input.Name)
		name = string(runes[:min(len(runes), 64-len([]rune(suffix)))]) + suffix
	}
	input.Name = name
	return s.createClientDevice(ctx, userID, u, input, applySettings(defaultSettings(), input.Settings))
}

func (s *Service) createClientDevice(ctx context.Context, userID string, u *userRuntime, input RegisterDeviceInput, settings PlaybackSettings) (RegisterDeviceResult, error) {
	now := s.options.Now()
	paused := timestamp(now)
	d := PersistedDevice{DeviceID: s.newID(), Kind: input.Kind, Name: input.Name, Capabilities: defaultCapabilities(), Volume: input.Volume, Muted: input.Muted, CreatedAt: now, LastSeenAt: now}
	p := PersistedZone{ZoneID: s.newID(), DeviceID: d.DeviceID, Queue: queue.EmptyQueue(), PositionSavedAt: now, Settings: settings}
	if err := s.checkIRReference(ctx, nil, userID, p.Settings.Convolution); err != nil {
		return RegisterDeviceResult{}, err
	}
	if err := s.transact(ctx, func(store *Store) error {
		if err := s.checkIRReference(ctx, store.tx, userID, p.Settings.Convolution); err != nil {
			return err
		}
		return store.CreateDevice(ctx, userID, d, p)
	}); err != nil {
		return RegisterDeviceResult{}, err
	}
	z := &zoneRuntime{persisted: p, device: d, intent: "pause", status: "idle", failures: []Failure{}, pausedAt: &paused, prepared: map[string]string{}}
	u.zones[p.ZoneID] = z
	u.devices[d.DeviceID] = z
	u.order = append(u.order, z)
	sortUser(u)
	result := RegisterDeviceResult{timestamp(now), deviceOf(z), s.zoneOf(z, nil)}
	s.publishDevice(userID, result.Device)
	s.publishZone(userID, result.Zone)
	return result, nil
}

func subsonicDeviceName(raw string) string {
	// Map 按码点读取，无效 UTF-8 会解码为 U+FFFD。
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	runes := []rune(strings.TrimSpace(name))
	if len(runes) == 0 {
		return "Subsonic 客户端"
	}
	return string(runes[:min(len(runes), 64)])
}

// EnsureClientDevice 按用户与规范后的第三方客户端名登记唯一的设置设备。
func (s *Service) EnsureClientDevice(ctx context.Context, userID, clientName string) (Device, Zone, error) {
	clientName = subsonicDeviceName(clientName)
	u, err := s.user(ctx, userID)
	if err != nil {
		return Device{}, Zone{}, err
	}
	userID = strings.ToLower(userID)
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, z := range u.order {
		z.mu.Lock()
		if z.device.Kind == "subsonic" && z.device.Name == clientName {
			device, zone := deviceOf(z), s.zoneOf(z, nil)
			z.mu.Unlock()
			return device, zone, nil
		}
		z.mu.Unlock()
	}
	result, err := s.createClientDevice(ctx, userID, u, RegisterDeviceInput{Name: clientName, Kind: "subsonic", Volume: 1}, SubsonicSettings())
	return result.Device, result.Zone, err
}

func (s *Service) TouchClientDevice(ctx context.Context, userID, deviceID string) error {
	_, err := s.editDevice(ctx, userID, deviceID, func(_ *zoneRuntime, d *PersistedDevice) error {
		if d.Kind != "subsonic" {
			return ErrInvalidInput
		}
		d.LastSeenAt = s.Now()
		// 快照和事件仍反映本次取流时间。数据库按已持久化的时间限频，只更新心跳字段。
		var exists bool
		err := s.db.QueryRowContext(ctx, `WITH device AS MATERIALIZED (
			SELECT id FROM playback_devices WHERE id=$1 AND user_id=$2
			AND NOT EXISTS (SELECT FROM playback_zones WHERE device_id=playback_devices.id AND archived)
		), touched AS (
			UPDATE playback_devices SET last_seen_at=$3 FROM device WHERE playback_devices.id=device.id
			AND playback_devices.last_seen_at <= $3::timestamptz - interval '1 minute'
		) SELECT EXISTS (SELECT FROM device)`, d.DeviceID, userID, d.LastSeenAt).Scan(&exists)
		if err != nil {
			return databaseError(err)
		}
		if !exists {
			return ErrNotFound
		}
		return nil
	})
	return err
}

func SubsonicSettings() PlaybackSettings {
	settings := defaultSettings()
	settings.Leveling = "off"
	settings.Gapless = false
	settings.Crossfade = false
	settings.Downmix, _ = NewDownmixDocument(DownmixSettings{Enabled: false})
	return settings
}
func (s *Service) RenameDevice(ctx context.Context, userID, deviceID, name string) (DeviceResult, error) {
	name = strings.TrimSpace(name)
	if !validID(deviceID) || !validName(name) {
		return DeviceResult{}, ErrInvalidInput
	}
	return s.updateDevice(ctx, userID, deviceID, func(z *zoneRuntime, d *PersistedDevice) error {
		if managedKind(d.Kind) || d.Kind == "subsonic" {
			return ErrInvalidInput
		}
		d.Name = name
		return nil
	})
}
func (s *Service) SetVolume(ctx context.Context, userID, deviceID string, volume float64, muted bool, expectedRevision ...int64) (DeviceResult, error) {
	if !validID(deviceID) || !finite(volume) || volume < 0 || volume > 1 {
		return DeviceResult{}, ErrInvalidInput
	}
	return s.updateDevice(ctx, userID, deviceID, func(z *zoneRuntime, d *PersistedDevice) error {
		if d.Kind == "subsonic" {
			return ErrClientPlayback
		}
		if len(expectedRevision) != 0 && (z.persisted.Revision != expectedRevision[0] || d.Muted != muted) {
			return ErrRevisionConflict
		}
		if d.Capabilities.Volume == "fixed" {
			return ErrVolumeFixed
		}
		d.VolumeDisplayOnly = false
		d.Volume = volume
		d.Muted = muted
		return nil
	})
}
func (s *Service) updateDevice(ctx context.Context, userID, deviceID string, update func(*zoneRuntime, *PersistedDevice) error) (DeviceResult, error) {
	return s.editDevice(ctx, userID, deviceID, func(z *zoneRuntime, d *PersistedDevice) error {
		if err := update(z, d); err != nil {
			return err
		}
		return s.transact(ctx, func(store *Store) error { return store.UpdateDevice(ctx, userID, *d) })
	})
}

func (s *Service) editDevice(ctx context.Context, userID, deviceID string, save func(*zoneRuntime, *PersistedDevice) error) (DeviceResult, error) {
	u, err := s.user(ctx, userID)
	if err != nil {
		return DeviceResult{}, err
	}
	userID = strings.ToLower(userID)
	if err := s.syncManaged(ctx, userID, u); err != nil {
		return DeviceResult{}, err
	}
	// 改名与登记共享用户注册表锁，避免同名后缀计算读取旧名称。
	u.mu.Lock()
	defer u.mu.Unlock()
	z := u.devices[strings.ToLower(deviceID)]
	if z == nil {
		return DeviceResult{}, ErrNotFound
	}
	z.dispatch.Lock()
	defer z.dispatch.Unlock()
	z.mu.Lock()
	if !z.visible() {
		z.mu.Unlock()
		return DeviceResult{}, ErrNotFound
	}
	previousRate := z.device.MaxSampleRate
	d := z.device
	if err := save(z, &d); err != nil {
		z.mu.Unlock()
		return DeviceResult{}, err
	}
	z.device = d
	if previousRate != d.MaxSampleRate && z.session != nil {
		s.scheduleRebuild(userID, z)
	}
	result := DeviceResult{timestamp(s.options.Now()), deviceOf(z)}
	z.mu.Unlock()
	s.publishDevice(userID, result.Device)
	return result, nil
}
func (s *Service) DeleteDevice(ctx context.Context, userID, deviceID string) error {
	if !validID(deviceID) {
		return ErrInvalidInput
	}
	u, err := s.user(ctx, userID)
	if err != nil {
		return err
	}
	if err = s.syncManaged(ctx, userID, u); err != nil {
		return err
	}
	return s.deleteDevice(ctx, userID, deviceID, nil)
}
func (s *Service) deleteDevice(ctx context.Context, userID, deviceID string, before *time.Time) error {
	u, err := s.user(ctx, userID)
	if err != nil {
		return err
	}
	userID = strings.ToLower(userID)
	u.mu.Lock()
	defer u.mu.Unlock()
	z := u.devices[strings.ToLower(deviceID)]
	if z == nil {
		if before != nil {
			return nil
		}
		return ErrNotFound
	}
	z.mu.Lock()
	related := []*zoneRuntime{z}
	var leader *zoneRuntime
	if z.leaderZoneID != "" {
		leader = u.zones[z.leaderZoneID]
		related = append(related, leader)
	}
	for _, m := range z.group {
		related = append(related, u.devices[m.DeviceID])
	}
	z.mu.Unlock()
	if leader != nil {
		related = groupChangeZones(u, leader, z)
	}
	unlock := lockGroupZones(related)
	defer unlock()
	if before == nil && !z.visible() {
		return ErrNotFound
	}
	if z.online || z.managedVisible {
		if before != nil {
			return nil
		}
		return ErrDeviceOnline
	}
	if before != nil && !z.device.LastSeenAt.Before(*before) {
		return nil
	}
	del := func(st *Store) error {
		if leader != nil {
			if err := st.changeGroupMember(ctx, userID, leader.persisted.ZoneID, z.device.DeviceID, false); err != nil {
				return err
			}
		}
		deleted, e := st.DeleteDevice(ctx, userID, z.device.DeviceID, before)
		if e == nil && !deleted {
			return ErrNotFound
		}
		return e
	}
	if leader != nil {
		tracks, e := s.loadSummaries(ctx, leader.persisted.Queue.Entries)
		if e != nil {
			return e
		}
		slots := slices.DeleteFunc(slices.Clone(leader.group), func(slot groupSlot) bool { return slot.DeviceID == z.device.DeviceID })
		err = s.changeRoster(ctx, userID, u, leader, slots, tracks, del)
		if err == nil && leader.visible() {
			s.publishDevice(userID, deviceOf(leader))
			s.publishZone(userID, s.zoneOf(leader, tracks))
		}
	} else {
		err = s.transact(ctx, del)
	}
	if err != nil {
		if before != nil && errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	for _, m := range z.group {
		member := u.devices[m.DeviceID]
		s.setMemberRole(userID, member, "", "")
	}
	z.deleted = true
	s.cancelTimers(z)
	s.closeSession(z)
	delete(u.devices, z.device.DeviceID)
	delete(u.zones, z.persisted.ZoneID)
	for i, entry := range u.order {
		if entry == z {
			u.order = append(u.order[:i], u.order[i+1:]...)
			break
		}
	}
	s.publish(userID, "device_removed", map[string]string{"device_id": z.device.DeviceID, "zone_id": z.persisted.ZoneID})
	return nil
}

func validCapabilities(c Capabilities) bool {
	if c.MaxChannels < 1 || c.MaxChannels > 64 || (c.DSD != "none" && c.DSD != "dop" && c.DSD != "native") || (c.Volume != "number" && c.Volume != "fixed") {
		return false
	}
	for _, f := range c.StreamFormats {
		if strings.TrimSpace(f.Codec) == "" || strings.TrimSpace(f.MIMEType) == "" || (f.MaxSampleRate != nil && *f.MaxSampleRate <= 0) || (f.MaxBitDepth != nil && *f.MaxBitDepth <= 0) {
			return false
		}
	}
	return true
}

// SetOutputState 是测试用在线接点，不分配输出会话，也不消费回报。
func (s *Service) SetOutputState(ctx context.Context, userID, deviceID string, state OutputState) (DeviceResult, error) {
	if !validID(deviceID) || (state.Capabilities != nil && !validCapabilities(*state.Capabilities)) {
		return DeviceResult{}, ErrInvalidInput
	}
	u, err := s.user(ctx, userID)
	if err != nil {
		return DeviceResult{}, err
	}
	userID = strings.ToLower(userID)
	u.mu.RLock()
	defer u.mu.RUnlock()
	z := u.devices[strings.ToLower(deviceID)]
	if z == nil {
		return DeviceResult{}, ErrNotFound
	}
	z.dispatch.Lock()
	defer z.dispatch.Unlock()
	z.mu.Lock()
	d, p := z.device, z.persisted
	if d.Kind == "subsonic" {
		z.mu.Unlock()
		return DeviceResult{}, ErrClientPlayback
	}
	if state.Capabilities != nil {
		d.Capabilities = cloneCapabilities(*state.Capabilities)
	}
	now := s.options.Now()
	d.LastSeenAt = now
	p.Revision++
	tracks, err := s.loadSummaries(ctx, p.Queue.Entries)
	if err != nil {
		z.mu.Unlock()
		return DeviceResult{}, err
	}
	p.PositionSeconds = positionAt(z, now, tracks)
	p.PositionSavedAt = now
	if err = s.transact(ctx, func(store *Store) error {
		if e := store.UpdateDevice(ctx, userID, d); e != nil {
			return e
		}
		return store.UpdateZone(ctx, userID, z.persisted, p)
	}); err != nil {
		z.mu.Unlock()
		return DeviceResult{}, err
	}
	z.device = d
	z.persisted = p
	z.online = state.Online
	if !state.Online {
		wasPlaying := z.intent == "play"
		s.cancelTimers(z)
		s.closeSession(z)
		s.pauseState(z, now)
		z.offlinePaused = wasPlaying
	}
	result := DeviceResult{timestamp(now), deviceOf(z)}
	zone := s.zoneOf(z, tracks)
	z.mu.Unlock()
	s.publishDevice(userID, result.Device)
	s.publishZone(userID, zone)
	return result, nil
}

// Cleanup 同时覆盖未加载的用户；删除前重新持锁核对在线状态与最后上线时间。
func (s *Service) Cleanup(ctx context.Context) error {
	if s.closed.Load() {
		return ErrClosed
	}
	if s.db == nil {
		return ErrDatabaseUnavailable
	}
	cutoff := s.options.Now().Add(-30 * 24 * time.Hour)
	rows, err := s.db.QueryContext(ctx, `SELECT user_id,id FROM playback_devices WHERE last_seen_at<$1 AND NOT EXISTS (SELECT FROM playback_zones z WHERE z.device_id=playback_devices.id AND z.archived) ORDER BY user_id,id`, cutoff)
	if err != nil {
		return databaseError(err)
	}
	type candidate struct{ userID, deviceID string }
	candidates := []candidate{}
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.userID, &c.deviceID); err != nil {
			rows.Close()
			return databaseError(err)
		}
		candidates = append(candidates, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return databaseError(err)
	}
	for _, c := range candidates {
		if err := s.deleteDevice(ctx, c.userID, c.deviceID, &cutoff); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) scheduleCleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed.Load() {
		s.cleanup = s.options.AfterFunc(time.Hour, func() {
			if err := s.Cleanup(s.ctx); err != nil {
				s.reportAsync("cleanup", "", "", err)
			}
			s.scheduleCleanup()
		})
	}
}
