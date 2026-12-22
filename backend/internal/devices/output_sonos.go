package devices

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/sonos"
	"github.com/qlqq/roomusic/backend/internal/devices/upnp"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

var errChangeOutputProtocol = errors.New("编组输出协议已切换")

func (s *Service) airplayOutputFor(o *deviceOutput, receiver airplay.Device) *airplayOutput {
	p := &airplayOutput{deviceOutput: o, receiver: receiver, sonosReceiver: s.sonosReceiver, clock: s.clock, credentials: s.airplayCredentials, registry: s.protocols["airplay"].registry}
	p.borrow = func(ctx context.Context, member zones.GroupMember) (*deviceOutput, error) {
		return s.borrowMember(ctx, o, member, true)
	}
	return p
}

// 物理占用按 Sonos 键维持，连接和凭据使用当前在线的 AirPlay 公告。
func (s *Service) sonosReceiver(ctx context.Context, device Device) (airplay.Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sonosReceiverLocked(ctx, device.airplayKey)
}
func (s *Service) sonosReceiverLocked(ctx context.Context, key string) (airplay.Device, error) {
	p := s.protocols["airplay"]
	if p.ctx == nil {
		return airplay.Device{}, zones.ErrNotFound
	}
	row, ok := p.registry.Lookup(key)
	if !ok || !row.Online || row.Capabilities.AirPlay == nil || row.Capabilities.AirPlay.AirPlayAddress == "" {
		return airplay.Device{}, zones.ErrNotFound
	}
	formats, err := s.formats(ctx)
	if err != nil {
		return airplay.Device{}, err
	}
	s.deviceProjection(formats)(&row)
	if err := airplayAvailable(row.Capabilities.AirPlay); err != nil {
		return airplay.Device{}, err
	}
	return airplayReceiver(row.Device), nil
}

func (s *Service) runSonos(o *deviceOutput, sub *zones.Subscription, base string, initial zones.Zone) {
	var position zones.ReleaseOutputInput
	defer func() { o.cancel(); o.manager.finishMembers(o); o.release(position) }()
	air := initial.Group != nil && initial.Group.Protocol == "airplay"
	for o.ctx.Err() == nil {
		var switched bool
		if air {
			receiver, err := s.sonosReceiver(o.ctx, o.device)
			if err != nil {
				sub.Close()
				o.manager.logger.Warn("Sonos 的 AirPlay 端点不可用", "error", err)
				return
			}
			p := s.airplayOutputFor(o, receiver)
			run, cancel, controlErr := o.manager.zones.ProtocolControl(o.ctx, o.actor.ID, o.sessionID, "airplay")
			if controlErr == nil {
				p.protocolContext = run
				err = p.serve(sub)
				switched = run.Err() != nil && o.ctx.Err() == nil
				cancel()
			} else {
				sub.Close()
				err = controlErr
				switched = errors.Is(err, zones.ErrGroupChanged)
			}
			seq, pos := p.heardPosition()
			position = zones.ReleaseOutputInput{StreamSeq: seq, StreamSeconds: pos}
			p.closeSource()
			p.closeSender()
			switched = switched || errors.Is(err, errChangeOutputProtocol) || o.manager.zones.ManagedOutputProtocol(o.actor.ID, o.sessionID) == "sonos"
			if err != nil && !switched && o.ctx.Err() == nil {
				o.manager.logger.Warn("Sonos 的 AirPlay 输出退出", "error", err)
			}
		} else {
			rooms := &nativeRooms{service: s, leader: o, joined: map[string]bool{}, missing: map[string]bool{}, volume: map[string]int{}}
			out := upnp.Output{Zones: o.manager.zones, Registry: s.upnp, UserID: o.actor.ID, DeviceID: o.deviceID, ZoneID: o.zoneID, SessionID: o.sessionID, BaseURL: base, Device: o.device.renderer, Logger: o.manager.logger, SonosRooms: rooms}
			position, switched = out.RunSwitchable(o.ctx, sub)
			if switched {
				ctx, cancel, err := o.manager.zones.ProtocolControl(o.ctx, o.actor.ID, o.sessionID, "airplay")
				if err == nil {
					err = rooms.leaveJoined(ctx)
					cancel()
				}
				if err != nil && !errors.Is(err, zones.ErrGroupChanged) && !errors.Is(err, context.Canceled) {
					o.manager.logger.Warn("切换前退出 Sonos 编组失败", "error", err)
					return
				}
			}
		}
		if !switched {
			return
		}
		air = o.manager.zones.ManagedOutputProtocol(o.actor.ID, o.sessionID) == "airplay"
		var err error
		sub, err = o.manager.zones.SubscribeOutput(o.ctx, o.actor.ID, o.sessionID)
		if err != nil {
			return
		}
	}
}

type nativeRooms struct {
	service         *Service
	leader          *deviceOutput
	joined, missing map[string]bool
	volume          map[string]int
	roster          []string
	checked         time.Time
	controlling     bool
}

func (n *nativeRooms) ownsMember(key string) bool {
	m := n.leader.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	owner := m.owners[key]
	return owner != nil && owner.leader == n.leader && owner.ctx.Err() == nil
}

func (n *nativeRooms) leaveJoined(ctx context.Context) error {
	m := n.leader.manager
	m.mu.Lock()
	var members []string
	for key, lease := range m.owners {
		if lease.leader == n.leader && lease.device.Kind == "sonos" && lease.ctx.Err() == nil {
			members = append(members, strings.TrimPrefix(key, "sonos:"))
		}
	}
	m.mu.Unlock()
	for _, id := range members {
		if !n.ownsMember("sonos:" + id) {
			continue
		}
		row, ok := n.service.upnp.Lookup("uuid:" + id)
		if !ok || !row.Online {
			continue
		}
		if err := leaveSonosMember(ctx, row.Device, n.leader.device.renderer.Sonos.UUID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) CheckSonosAirPlay(ctx context.Context, keys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		endpoint, err := s.airplayKey(ctx, key)
		if err != nil {
			return err
		}
		if _, err = s.sonosReceiverLocked(ctx, endpoint); err != nil {
			return err
		}
	}
	return nil
}

// 一并预约物理组主和成员，网络往返期间其他设备可以继续枚举、认领。
func (s *Service) DetachSonosMember(ctx context.Context, user, leader, key string) error {
	m := s.output
	keys := []string{leader, key}
	s.mu.Lock()
	for _, k := range keys {
		if pending, ok := m.handovers[k]; ok {
			s.mu.Unlock()
			return &zones.DeviceBusyError{Occupant: pending}
		}
	}
	m.mu.Lock()
	o := m.owners[key]
	owner := m.owners[leader]
	allowed := (o == nil || o.actor.ID == user && o.leader != nil && o.leader.udn == leader) && (owner == nil || owner.actor.ID == user)
	m.mu.Unlock()
	if !allowed {
		s.mu.Unlock()
		return nil
	}
	for _, k := range keys {
		m.handovers[k] = zones.DeviceOccupant{UserID: user}
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		for _, k := range keys {
			delete(m.handovers, k)
		}
		s.mu.Unlock()
	}()
	if o != nil {
		o.sonosControl.Lock()
	}
	if row, ok := s.upnp.Lookup("uuid:" + strings.TrimPrefix(key, "sonos:")); ok && row.Online {
		if err := leaveSonosMember(ctx, row.Device, strings.TrimPrefix(leader, "sonos:")); err != nil {
			if o != nil {
				o.sonosControl.Unlock()
			}
			return err
		}
	}
	m.mu.Lock()
	if m.owners[key] == o && o != nil {
		o.cancel()
	}
	m.mu.Unlock()
	if o != nil {
		o.sonosControl.Unlock()
		<-o.done
	}
	return nil
}

func leaveSonosMember(ctx context.Context, d upnp.Device, leader string) error {
	state, err := d.GetZoneGroupState(ctx)
	if err != nil {
		return err
	}
	if g, ok := state.RoomGroup(d.Sonos.UUID); !ok || g.Coordinator != leader {
		return nil
	}
	if err := d.Standalone(ctx); err != nil {
		return err
	}
	return d.WaitCoordinator(ctx, d.Sonos.UUID)
}

func (n *nativeRooms) Reconcile(ctx context.Context, d upnp.Device, zone zones.Zone, playing bool) error {
	owner := n.leader
	zs := owner.manager.zones
	roster := zs.ProtocolMembers(owner.actor.ID, owner.sessionID, "sonos")
	ids := make([]string, 0, len(roster))
	for _, m := range roster {
		ids = append(ids, m.DeviceID)
	}
	due := time.Since(n.checked) >= 5*time.Second
	start := !n.controlling && (zone.Intent == "play" && zone.Stream != nil || len(roster) > 1)
	if !due && !start && slices.Equal(ids, n.roster) {
		return n.syncVolumes(ctx, d, roster, false)
	}
	state, err := d.GetZoneGroupState(ctx)
	if err != nil {
		return err
	}
	g, ok := state.RoomGroup(d.Sonos.UUID)
	if !ok {
		return fmt.Errorf("Sonos 房间缺席")
	}
	if (n.controlling || playing || slices.ContainsFunc(roster, func(m zones.GroupMember) bool { return m.Confirmed })) && g.Coordinator != d.Sonos.UUID {
		return upnp.ErrExternalGroup
	}
	if start {
		changed, err := n.isolate(ctx, d, g, roster)
		if err != nil {
			return err
		}
		if changed {
			if err = d.WaitStandalone(ctx); err != nil {
				return err
			}
			state, err = d.GetZoneGroupState(ctx)
			if err != nil {
				return err
			}
		}
		n.controlling = true
	}
	present := map[string]bool{}
	for _, m := range roster {
		if m.DeviceID == owner.deviceID {
			continue
		}
		id := strings.TrimPrefix(m.UDN, "sonos:")
		present[id] = true
		if err := n.reconcileMember(ctx, state, d.Sonos.UUID, m, id); err != nil && !errors.Is(err, zones.ErrNotFound) {
			return err
		}
	}
	for id := range n.joined {
		if !present[id] {
			delete(n.joined, id)
			delete(n.volume, "sonos:"+id)
		}
	}
	n.checked = time.Now()
	n.roster = ids
	return n.syncVolumes(ctx, d, roster, true)
}

// 已经属于持久组的房间一并恢复。其他房间继续由移交后的协调者播放。
func (n *nativeRooms) isolate(ctx context.Context, d upnp.Device, g sonos.ZoneGroup, roster []zones.GroupMember) (bool, error) {
	if g.Coordinator != d.Sonos.UUID {
		return true, d.Standalone(ctx)
	}
	var candidates []sonos.Room
	for _, room := range g.Members {
		if !otherRoom(room, d.Sonos.UUID) || slices.ContainsFunc(roster, func(m zones.GroupMember) bool { return m.UDN == "sonos:"+room.UUID }) {
			continue
		}
		candidates = append(candidates, room)
	}
	if len(candidates) > 0 {
		return true, n.delegate(ctx, d, candidates, g.Members)
	}
	return false, nil
}

func otherRoom(room sonos.Room, id string) bool {
	return room.UUID != id && bool(!room.Invisible && !room.Bridge)
}

// 优先选择已在线的房间。尚未独立发现时，核对拓扑给出的描述和 UUID 后再交接。
func (n *nativeRooms) delegate(ctx context.Context, d upnp.Device, candidates, members []sonos.Room) error {
	var target upnp.Device
	for _, room := range candidates {
		if row, ok := n.service.upnp.Lookup("uuid:" + room.UUID); ok && row.Online {
			target = row.Device
			break
		}
	}
	if target.Sonos == nil {
		for _, room := range candidates {
			if _, known := n.service.upnp.Lookup("uuid:" + room.UUID); known || room.Location == "" {
				continue
			}
			device, err := n.service.upnp.Probe(ctx, room.Location)
			if err == nil && device.Sonos != nil && device.Sonos.UUID == room.UUID {
				target = device
				break
			}
		}
	}
	if target.Sonos == nil {
		return errors.New("缺少可交接的在线 Sonos 协调者")
	}
	state, err := d.GetTransportInfo(ctx)
	if err != nil {
		return err
	}
	var uri string
	if state == "PLAYING" {
		uri, _, err = d.TrackPosition(ctx)
		if err != nil {
			return err
		}
	}
	if err = d.Delegate(ctx, target.Sonos.UUID); err != nil {
		return err
	}
	var expected []string
	for _, room := range members {
		if otherRoom(room, d.Sonos.UUID) {
			expected = append(expected, room.UUID)
		}
	}
	if err = target.WaitCoordinator(ctx, target.Sonos.UUID, expected...); err != nil {
		return err
	}
	if state == "PLAYING" {
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		for {
			playing, err := target.GetTransportInfo(check)
			if err != nil {
				return err
			}
			media, _, err := target.TrackPosition(check)
			if err != nil {
				return err
			}
			if playing == "PLAYING" && media == uri {
				break
			}
			select {
			case <-check.Done():
				return check.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	return nil
}

func (n *nativeRooms) reconcileMember(ctx context.Context, state upnp.ZoneGroupState, leaderID string, m zones.GroupMember, id string) error {
	owner := n.leader
	zs := owner.manager.zones
	report := func(status string) error {
		return zs.ReportGroupMember(ctx, owner.actor.ID, owner.sessionID, m.DeviceID, status)
	}
	group, found := state.RoomGroup(id)
	if !found {
		if err := report("offline"); err != nil {
			return err
		}
		n.missing[id] = true
		delete(n.joined, id)
		n.service.releaseNativeLease(owner, m.UDN)
		return nil
	}
	externalGroup := group.Coordinator == id && slices.ContainsFunc(group.Members, func(room sonos.Room) bool { return otherRoom(room, id) })
	moved := m.Confirmed || !m.Explicit && (externalGroup || group.Coordinator != id)
	if n.missing[id] {
		moved = group.Coordinator != id || externalGroup
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if group.Coordinator != leaderID && moved {
		if err := zs.RemoveExternalMember(ctx, owner.actor.ID, owner.sessionID, m.DeviceID); err != nil {
			return err
		}
		n.service.releaseNativeLease(owner, m.UDN)
		delete(n.joined, id)
		delete(n.missing, id)
		return nil
	}
	if !n.joined[id] || m.State != "active" || !n.ownsMember(m.UDN) {
		lease, err := n.service.borrowMember(ctx, owner, m, true)
		if err != nil {
			var busy *zones.DeviceBusyError
			if errors.As(err, &busy) {
				return report("busy")
			}
			return report("offline")
		}
		err = n.join(ctx, lease, m, id, group, leaderID)
		lease.endMediaBorrow()
		if err != nil {
			if errors.Is(err, zones.ErrNotFound) {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			owner.manager.logger.Warn("Sonos 成员加入失败", "device_id", m.DeviceID, "error", err)
			return report("dropped")
		}
	}

	delete(n.missing, id)
	return nil
}

func (n *nativeRooms) join(ctx context.Context, lease *deviceOutput, m zones.GroupMember, id string, group sonos.ZoneGroup, leaderID string) error {
	lease.sonosControl.Lock()
	defer lease.sonosControl.Unlock()
	if lease.ctx.Err() != nil {
		return zones.ErrNotFound
	}
	zs := n.leader.manager.zones
	owner := n.leader
	if group.Coordinator != leaderID {
		if err := zs.ReportGroupMember(ctx, owner.actor.ID, owner.sessionID, m.DeviceID, "joining"); err != nil {
			return err
		}
		d := lease.device.renderer
		if group.Coordinator == id {
			changed, err := n.isolate(ctx, d, group, nil)
			if err != nil {
				return err
			}
			if changed {
				if err := d.WaitStandalone(ctx); err != nil {
					return err
				}
			}
		}
		if err := d.SetAVTransportURI(ctx, "x-rincon:"+leaderID, ""); err != nil {
			return err
		}
		if err := d.WaitCoordinator(ctx, leaderID); err != nil {
			return err
		}
	}
	if err := zs.ReportGroupMember(ctx, owner.actor.ID, owner.sessionID, m.DeviceID, "active"); err != nil {
		return err
	}
	n.joined[id] = true
	return nil
}

func (s *Service) releaseNativeLease(leader *deviceOutput, key string) {
	s.output.mu.Lock()
	if o := s.output.owners[key]; o != nil && o.leader == leader {
		o.cancel()
	}
	s.output.mu.Unlock()
}

func (n *nativeRooms) syncVolumes(ctx context.Context, leader upnp.Device, roster []zones.GroupMember, read bool) error {
	o := n.leader
	for _, m := range roster {
		d := leader
		lease := o
		if m.Fixed {
			continue
		}
		if m.DeviceID != o.deviceID {
			id := strings.TrimPrefix(m.UDN, "sonos:")
			o.manager.mu.Lock()
			lease = o.manager.owners[m.UDN]
			o.manager.mu.Unlock()
			if !n.joined[id] || lease == nil || lease.leader != o || lease.ctx.Err() != nil {
				continue
			}
			row, ok := n.service.upnp.Lookup("uuid:" + id)
			if !ok || !row.Online {
				continue
			}
			d = row.Device
		}
		volumeCtx, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(lease.ctx, cancel)
		err := n.syncVolume(volumeCtx, lease.ctx, d, m, read)
		stop()
		cancel()
		if err != nil {
			if m.DeviceID == o.deviceID || ctx.Err() != nil {
				return err
			}
			o.manager.logger.Warn("同步 Sonos 成员音量失败", "device_id", m.DeviceID, "error", err)
		}
	}
	return nil
}

func (n *nativeRooms) refused(d upnp.Device, action string, err error) bool {
	if !upnp.Rejected(err) {
		return false
	}
	n.leader.manager.logger.Warn("设备拒绝了命令", "event", "devices.output.rejected", "module", "sonos", "udn", d.UDN, "action", action, "error", err)
	return true
}

func (n *nativeRooms) syncVolume(ctx, lease context.Context, d upnp.Device, m zones.GroupMember, read bool) error {
	value := int(math.Round(m.Volume * 100))
	if m.Muted {
		value = 0
	}
	last, known := n.volume[m.UDN]
	if !m.VolumeDisplayOnly && (!known || value != last) {
		// 被拒的值也记成已发送，同一个值不再重试。
		if err := d.SetVolume(ctx, value); err != nil && !n.refused(d, "SetVolume", err) {
			return err
		}
		n.volume[m.UDN] = value
	} else if read {
		got, err := d.GetVolume(ctx)
		if err != nil {
			// 读回被拒只跳过这一次；每 5 秒读一次，不逐次记日志。
			if upnp.Rejected(err) {
				return nil
			}
			return err
		}
		if got != value || m.VolumeDisplayOnly {
			o := n.leader
			accepted, err := o.manager.zones.ReportGroupVolume(ctx, o.actor.ID, o.sessionID, m, got, lease)
			if err != nil {
				return err
			}
			if !accepted {
				delete(n.volume, m.UDN)
				return nil
			}
		}
		n.volume[m.UDN] = got
	}
	return nil
}
