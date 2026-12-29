package zones

import (
	"context"
	"errors"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

// 名单、能力刷新和清理共用一个提交边界；调用方持有用户及所有相关播放区的锁。
func (s *Service) changeRoster(ctx context.Context, userID string, u *userRuntime, leader *zoneRuntime, slots []groupSlot, tracks map[string]catalog.TrackSummary, write func(*Store) error) error {
	before := leader.effectiveProtocol
	if before == "" {
		before = leader.outputProtocol()
	}
	after := leader.protocolFor(slots)
	switched := before != after
	p := leader.persisted
	if switched && leader.session != nil {
		p.PositionSeconds = positionAt(leader, s.Now(), tracks)
		p.PositionSavedAt = s.Now()
	}
	p.Revision++
	if err := s.transact(ctx, func(st *Store) error {
		if write != nil {
			if err := write(st); err != nil {
				return err
			}
		}
		if switched {
			if _, err := st.tx.ExecContext(ctx, "UPDATE playback_group_members SET sonos_confirmed=false WHERE leader_zone_id=$1 AND sonos_confirmed", p.ZoneID); err != nil {
				return err
			}
		}
		return st.UpdateZone(ctx, userID, leader.persisted, p)
	}); err != nil {
		return err
	}
	for _, old := range leader.group {
		index := slices.IndexFunc(slots, func(next groupSlot) bool { return old.DeviceID == next.DeviceID })
		if switched && index >= 0 {
			slots[index].explicit = false
		}
		if index < 0 || !slots[index].expected() {
			leader.removeMemberStreams(old.DeviceID)
		}
		if index < 0 {
			if m := u.devices[old.DeviceID]; m != nil && m.leaderZoneID == p.ZoneID {
				s.setMemberRole(userID, m, "", "")
			}
		}
	}
	leader.persisted, leader.group, leader.effectiveProtocol = p, slots, after
	leader.groupEpoch++
	if switched && leader.cancelProtocol != nil {
		leader.cancelProtocol()
		leader.protocolContext, leader.cancelProtocol = nil, nil
	}
	if leader.cancelGroup != nil {
		leader.cancelGroup()
		leader.groupContext, leader.cancelGroup = nil, nil
	}
	for i, slot := range slots {
		if switched {
			leader.group[i].confirmed = false
			if slot.State == "active" || slot.State == "joining" {
				leader.group[i].State = "waiting"
			}
		}
		member := u.devices[slot.DeviceID]
		s.setMemberRole(userID, member, p.ZoneID, after)
	}
	if switched && leader.session != nil {
		s.cancelRebuild(leader)
		s.openSession(userID, leader, tracks, false)
		if leader.intent == "pause" {
			s.pauseState(leader, s.Now())
			s.schedulePause(userID, leader)
		}
	} else {
		s.regroupNext(userID, leader)
	}
	return nil
}

func (s *Service) setMemberRole(user string, member *zoneRuntime, leader, protocol string) {
	if member.leaderZoneID == leader && member.memberProtocol == protocol {
		return
	}
	member.leaderZoneID, member.memberProtocol = leader, protocol
	if leader != "" {
		member.offlinePaused = false
		if member.autoplay.cancel != nil {
			member.autoplay.cancel()
		}
	}
	if member.visible() {
		s.publishDevice(user, deviceOf(member))
	}
}

var ErrGroupChanged = errors.New("编组已改变")

type groupEpochKey struct{}
type protocolControlKey struct{}

// GroupControl 对应一次名单快照，名单或协议变化会撤销在途的网络动作。
func (s *Service) GroupControl(parent context.Context, user, session, protocol string) (context.Context, context.CancelFunc, error) {
	return s.controlContext(parent, user, session, protocol, true)
}
func (s *Service) ProtocolControl(parent context.Context, user, session, protocol string) (context.Context, context.CancelFunc, error) {
	return s.controlContext(parent, user, session, protocol, false)
}
func (s *Service) controlContext(parent context.Context, user, session, protocol string, roster bool) (context.Context, context.CancelFunc, error) {
	out, err := s.findOutput(user, session)
	if err != nil {
		return nil, nil, err
	}
	z := out.zone
	z.mu.Lock()
	defer z.mu.Unlock()
	if err := outputError(out); err != nil {
		return nil, nil, err
	}
	if z.outputProtocol() != protocol {
		return nil, nil, ErrGroupChanged
	}
	var lifetime context.Context
	if roster {
		if z.groupContext == nil {
			z.groupContext, z.cancelGroup = context.WithCancel(s.ctx)
		}
		lifetime = z.groupContext
		lifetime = context.WithValue(lifetime, groupEpochKey{}, z.groupEpoch)
	} else {
		if z.protocolContext == nil {
			z.protocolContext, z.cancelProtocol = context.WithCancel(s.ctx)
		}
		lifetime = z.protocolContext
		lifetime = context.WithValue(lifetime, protocolControlKey{}, lifetime)
	}
	ctx, cancel := context.WithCancel(lifetime)
	stop := context.AfterFunc(parent, cancel)
	if parent.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }, nil
}
func (z *zoneRuntime) checkGroupEpoch(ctx context.Context) error {
	if lifetime, ok := ctx.Value(protocolControlKey{}).(context.Context); ok && lifetime != z.protocolContext {
		return ErrGroupChanged
	}
	if epoch, ok := ctx.Value(groupEpochKey{}).(uint64); ok && (epoch != z.groupEpoch || ctx.Err() != nil) {
		return ErrGroupChanged
	}
	return ctx.Err()
}

// DisbandExternalGroup 在主房间已加入其他组时一次性清除旧组的归属。
func (s *Service) DisbandExternalGroup(ctx context.Context, user, session string) error {
	out, err := s.findOutput(user, session)
	if err != nil {
		return err
	}
	u, err := s.user(ctx, user)
	if err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	z := out.zone
	z.mu.Lock()
	group := []*zoneRuntime{z}
	for _, slot := range z.group {
		group = append(group, u.devices[slot.DeviceID])
	}
	z.mu.Unlock()
	unlock := lockGroupZones(group)
	defer unlock()
	if err := outputError(out); err != nil {
		return err
	}
	if err := z.checkGroupEpoch(ctx); err != nil {
		return err
	}

	tracks, err := s.loadSummaries(ctx, z.persisted.Queue.Entries)
	if err != nil {
		return err
	}
	if len(group) > 1 {
		err = s.changeRoster(ctx, user, u, z, nil, tracks, func(st *Store) error {
			_, err := st.tx.ExecContext(ctx, "DELETE FROM playback_group_members WHERE leader_zone_id=$1", z.persisted.ZoneID)
			return err
		})
		if err != nil {
			return err
		}
	}

	s.publishDevice(user, deviceOf(z))
	s.publishZone(user, s.zoneOf(z, tracks))
	_, err = s.commandFromOutputLocked(context.WithoutCancel(ctx), out, "pause")
	return err
}
