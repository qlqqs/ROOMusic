package zones

import (
	"context"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

// GroupMembers 返回当前编组，主设备排在第一位；单设备输出返回空集合。
func (s *Service) GroupMembers(userID, sessionID string) []GroupMember {
	members := s.ProtocolMembers(userID, sessionID, "")
	if len(members) == 1 {
		return nil
	}
	return members
}

// ProtocolMembers 包含主房间和同一代次的成员；协议不符时返回空集合。
func (s *Service) ProtocolMembers(userID, sessionID, want string) []GroupMember {
	out, err := s.findOutput(userID, sessionID)
	if err != nil || !out.managed {
		return nil
	}
	u, err := s.user(s.ctx, userID)
	if err != nil {
		return nil
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	z := out.zone
	z.mu.Lock()
	if outputError(out) != nil || want != "" && z.outputProtocol() != want {
		z.mu.Unlock()
		return nil
	}
	protocol := z.outputProtocol()
	members := []GroupMember{groupMemberOf(z.device, "active", protocol)}
	epoch := z.groupEpoch
	members[0].Epoch = epoch
	slots := slices.Clone(z.group)
	z.mu.Unlock()
	for _, m := range slots {
		member := u.devices[m.DeviceID]
		member.mu.Lock()
		row := groupMemberOf(member.device, m.State, protocol)
		row.Epoch, row.Confirmed, row.Explicit = epoch, m.confirmed, m.explicit
		members = append(members, row)
		member.mu.Unlock()
	}
	return members
}

// 后台认领与显式移出的物理操作串行；移出持有预约直到组关系提交。
func (s *Service) CanRejoinGroup(userID, sessionID, deviceID, udn string) bool {
	out, err := s.findOutput(userID, sessionID)
	if err != nil || !out.managed {
		return false
	}
	u, err := s.user(s.ctx, userID)
	if err != nil {
		return false
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	member := u.devices[deviceID]
	if member == nil {
		return false
	}
	out.zone.mu.Lock()
	active := outputError(out) == nil
	zoneID := out.zone.persisted.ZoneID
	out.zone.mu.Unlock()
	member.mu.Lock()
	defer member.mu.Unlock()
	return active && member.acquisition == nil && member.leaderZoneID == zoneID && member.device.ExternalID == udn
}

func groupMemberOf(d PersistedDevice, state, protocol string) GroupMember {
	rate := d.MaxSampleRate
	if protocol == "airplay" {
		rate = d.groupCapability().airplayRate
	}
	return GroupMember{DeviceID: d.DeviceID, UDN: d.ExternalID, State: state, Volume: d.Volume, Muted: d.Muted, VolumeDisplayOnly: d.VolumeDisplayOnly, Fixed: d.Capabilities.Volume == "fixed", SyncDelayMS: d.SyncDelayMS, MaxSampleRate: rate}
}

func (s *Service) ReportGroupMember(ctx context.Context, userID, sessionID, deviceID, state string) error {
	switch state {
	case "active", "joining", "waiting", "dropped", "offline", "busy":
	default:
		return ErrInvalidInput
	}
	out, err := s.findOutput(userID, sessionID)
	if err != nil {
		return err
	}
	z := out.zone
	z.dispatch.Lock()
	defer z.dispatch.Unlock()
	z.mu.Lock()
	defer z.mu.Unlock()
	if err = outputError(out); err != nil {
		return err
	}
	if err := z.checkGroupEpoch(ctx); err != nil {
		return err
	}
	if !out.managed || GroupProtocol(z.device.Kind) == "" {
		return ErrGroupUnsupported
	}
	return s.setGroupStateLocked(ctx, out.userID, z, strings.ToLower(deviceID), state)
}
func (s *Service) setGroupStateLocked(ctx context.Context, userID string, z *zoneRuntime, id, state string) error {
	for i, m := range z.group {
		if m.DeviceID != id {
			continue
		}
		confirm := state == "active" && z.outputProtocol() == "sonos" && !m.confirmed
		if m.State == state && !confirm {
			return nil
		}
		slots := slices.Clone(z.group)
		slots[i].State = state
		if confirm {
			slots[i].confirmed = true
			slots[i].explicit = false
		}
		return s.updateGroupProjection(ctx, userID, z, slots)
	}
	return ErrNotFound
}

// 成员状态仅在内存中保存，但区版本需要持久递增，客户端才会接收这次增量。
func (s *Service) updateGroupProjection(ctx context.Context, userID string, z *zoneRuntime, slots []groupSlot) error {
	p := z.persisted
	p.Revision++
	tracks, err := s.loadSummaries(ctx, p.Queue.Entries)
	if err != nil {
		return err
	}
	if err = s.transact(ctx, func(st *Store) error {
		for i, m := range slots {
			if m.confirmed != z.group[i].confirmed {
				if _, err := st.tx.ExecContext(ctx, "UPDATE playback_group_members SET sonos_confirmed=$3 WHERE leader_zone_id=$1 AND device_id=$2", p.ZoneID, m.DeviceID, m.confirmed); err != nil {
					return err
				}
			}
		}
		return st.UpdateZone(ctx, userID, z.persisted, p)
	}); err != nil {
		return err
	}
	z.persisted = p
	s.applyGroupProjection(userID, z, slots)
	if z.visible() {
		s.publishZone(userID, s.zoneOf(z, tracks))
	}
	return nil
}

func (m groupSlot) expected() bool { return m.State != "offline" && m.State != "busy" }

// 注册表已完成本轮同步。用户写锁保护组关系，采样率和可见性使用本轮成员设备的快照。
func (s *Service) refreshGroupProjection(ctx context.Context, userID string, u *userRuntime) error {
	for _, leader := range u.order {
		leader.mu.Lock()
		group := []*zoneRuntime{leader}
		for _, m := range leader.group {
			group = append(group, u.devices[m.DeviceID])
		}
		leader.mu.Unlock()
		if len(group) == 1 {
			continue
		}
		unlock := lockGroupZones(group)
		slots := slices.Clone(leader.group)
		stateChanged := false
		for i, member := range group[1:] {
			m := &slots[i]
			m.capability = member.device.groupCapability()
			m.maxSampleRate = member.device.MaxSampleRate
			switch {
			case !member.managedVisible:
				m.State = "offline"
			case member.occupiedBy != nil && !strings.EqualFold(member.occupiedBy.UserID, userID):
				m.State = "busy"
			case m.State == "offline" && leader.outputProtocol() != "sonos" || m.State == "busy":
				m.State = "waiting"
			}
			stateChanged = stateChanged || m.maxSampleRate != leader.group[i].maxSampleRate || m.capability != leader.group[i].capability || m.State != leader.group[i].State
		}
		var err error
		changed := leader.protocolFor(slots) != leader.effectiveProtocol
		for i, m := range slots {
			changed = changed || m.capability != leader.group[i].capability
		}
		if changed {
			var tracks map[string]catalog.TrackSummary
			tracks, err = s.loadSummaries(ctx, leader.persisted.Queue.Entries)
			if err == nil {
				keep := make([]groupSlot, 0, len(slots))
				var removed []*zoneRuntime
				for _, slot := range slots {
					if leader.protocolFor(append(keep, slot)) == "" {
						removed = append(removed, u.devices[slot.DeviceID])
						continue
					}
					keep = append(keep, slot)
				}
				err = s.changeRoster(ctx, userID, u, leader, keep, tracks, func(st *Store) error {
					for _, m := range removed {
						if err := st.changeGroupMember(ctx, userID, leader.persisted.ZoneID, m.device.DeviceID, false); err != nil {
							return err
						}
					}
					return nil
				})
				if err == nil {
					s.publishDevice(userID, deviceOf(leader))
					s.publishZone(userID, s.zoneOf(leader, tracks))
				}
			}
		} else if stateChanged {
			err = s.updateGroupProjection(ctx, userID, leader, slots)
		}

		unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func (leader *zoneRuntime) removeMemberStreams(id string) {
	for _, h := range []*renderHandle{leader.currentHandle, leader.nextHandle} {
		if h != nil {
			h.removeGroupMember(id)
		}
	}
}

func (z *zoneRuntime) zoneGroup() *ZoneGroup {
	if len(z.group) == 0 {
		return nil
	}
	members := make([]GroupMemberState, len(z.group))
	for i, m := range z.group {
		members[i] = m.GroupMemberState
	}
	return &ZoneGroup{Protocol: z.outputProtocol(), Members: members}
}

// 只重协商尚待播放的接续流。已经打开的流冻结成员与格式，失去占用的成员立即失去原令牌。
func (s *Service) applyGroupProjection(userID string, leader *zoneRuntime, slots []groupSlot) {
	rebuild := false
	for i, next := range slots {
		prev := leader.group[i]
		if prev.expected() && !next.expected() {
			leader.removeMemberStreams(next.DeviceID)
		}
		formatChanged := prev.maxSampleRate != next.maxSampleRate || prev.capability.airplayRate != next.capability.airplayRate || prev.capability.airplayBits != next.capability.airplayBits
		if prev.expected() != next.expected() || next.expected() && formatChanged {
			rebuild = true
		}
	}
	leader.group = slots
	if rebuild {
		s.regroupNext(userID, leader)
	}
}

func (s *Service) regroupNext(userID string, leader *zoneRuntime) {
	if h := leader.nextHandle; h != nil && leader.outputProtocol() != "sonos" {
		s.scheduleNextRebuild(userID, leader, h, 0)
	}
}

// ReportGroupVolume 只应用同次租约和成员快照的设备回读；设备静音期间保留原音量。
func (s *Service) ReportGroupVolume(ctx context.Context, user, session string, expected GroupMember, volume int, lease context.Context) (bool, error) {
	out, err := s.findOutput(user, session)
	if err != nil {
		return false, err
	}
	u, err := s.user(ctx, user)
	if err != nil {
		return false, err
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	member := u.devices[expected.DeviceID]
	if member == nil {
		return false, nil
	}
	leader := out.zone
	rooms := []*zoneRuntime{leader}
	if member != leader {
		rooms = append(rooms, member)
	}
	unlock := lockGroupZones(rooms)
	defer unlock()
	if err := outputError(out); err != nil {
		return false, err
	}
	if err := leader.checkGroupEpoch(ctx); err != nil {
		return false, err
	}
	d := member.device
	if !out.managed || lease.Err() != nil || leader.groupEpoch != expected.Epoch || member != leader && member.leaderZoneID != leader.persisted.ZoneID {
		return false, nil
	}
	unchanged := d.Volume == expected.Volume && d.Muted == expected.Muted && d.VolumeDisplayOnly == expected.VolumeDisplayOnly
	if !unchanged || d.ExternalID != expected.UDN || d.Muted || d.Capabilities.Volume == "fixed" {
		return false, nil
	}
	d.Volume, d.VolumeDisplayOnly = float64(volume)/100, false
	if err := s.transact(ctx, func(st *Store) error { return st.UpdateDevice(ctx, user, d) }); err != nil {
		return false, err
	}
	member.device = d
	s.publishDevice(user, deviceOf(member))
	return true, nil
}

func (s *Service) ReportGroupMemberAt(ctx context.Context, user, session, id, state string, epoch uint64) error {
	return s.ReportGroupMember(context.WithValue(ctx, groupEpochKey{}, epoch), user, session, id, state)
}
