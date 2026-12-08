package devices

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/devices/lan"
	"github.com/qlqq/roomusic/backend/internal/devices/slimproto"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

var _ zones.GroupOutputs = (*Service)(nil)

func (s *Service) AcquireMember(ctx context.Context, userID, leaderID, deviceID, udn string, takeover bool) error {
	if zones.GroupProtocol(lan.DeviceKind(udn)) == "" || leaderID == "" {
		return zones.ErrGroupUnsupported
	}
	return s.acquire(ctx, userID, deviceID, udn, zones.Capabilities{}, takeover, leaderID, nil)
}

func (m *outputManager) leader(userID, deviceID, kind string) *deviceOutput {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.owners {
		if o.leader == nil && o.actor.ID == userID && o.deviceID == deviceID && (o.device.Kind == kind || o.device.Kind == "sonos" && kind == "airplay" || o.device.Kind == "airplay" && kind == "sonos") && o.ctx.Err() == nil {
			return o
		}
	}
	return nil
}

func (m *outputManager) claimMember(leader *deviceOutput, deviceID string, device Device) error {
	run, cancel := context.WithCancel(leader.ctx)
	o := &deviceOutput{leader: leader, manager: m, actor: leader.actor, device: device, deviceID: deviceID,
		udn: device.UDN, ctx: run, cancel: cancel, done: make(chan struct{})}
	m.mu.Lock()
	if run.Err() != nil {
		m.mu.Unlock()
		cancel()
		return zones.ErrGroupUnsupported
	}
	m.owners[o.udn] = o
	m.mu.Unlock()
	var disconnected <-chan struct{}
	if device.slimPlayer != nil {
		disconnected = device.slimPlayer.Done()
	}
	go func() {
		select {
		case <-run.Done():
		case <-disconnected:
			cancel()
		}
		m.mu.Lock()
		borrowed := o.borrowed
		m.mu.Unlock()
		if borrowed != nil {
			<-borrowed
		}
		m.mu.Lock()
		delete(m.owners, o.udn)
		close(o.done)
		m.mu.Unlock()
	}()
	return nil
}

func (s *Service) ReleaseMember(ctx context.Context, userID, udn string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.output
	m.mu.Lock()
	o := m.owners[udn]
	m.mu.Unlock()
	if o != nil && o.leader != nil && o.actor.ID == userID {
		o.cancel()
		s.waitOutputsLocked([]*deviceOutput{o})
	}
	return nil
}

// 显式加入已经通过接管检查。恢复持久编组时只认领空闲播放器。
func (s *Service) borrowMember(ctx context.Context, leader *deviceOutput, member zones.GroupMember, rejoin bool) (*deviceOutput, error) {
	m := s.output
	if rejoin {
		if err := s.acquire(ctx, leader.actor.ID, member.DeviceID, member.UDN, zones.Capabilities{}, false, leader.deviceID, leader); err != nil {
			return nil, err
		}
	}
	for {
		m.mu.Lock()
		o := m.owners[member.UDN]
		if o == nil || o.ctx.Err() != nil {
			m.mu.Unlock()
			return nil, zones.ErrNotFound
		}
		if o.leader != leader || o.borrowed != nil && o.device.Kind == "slimproto" {
			m.mu.Unlock()
			return nil, &zones.DeviceBusyError{Occupant: zones.DeviceOccupant{UserID: o.actor.ID, DisplayName: o.actor.Username}}
		}
		previous := o.borrowed
		if previous == nil {
			o.borrowed = make(chan struct{})
			m.mu.Unlock()
			return o, nil
		}
		m.mu.Unlock()
		// 同一主输出上次借用正在关闭媒体，归还后重新核对租约。
		select {
		case <-previous:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-o.ctx.Done():
			return nil, zones.ErrNotFound
		}
	}
}

// 渲染流结束时交还媒体使用权，物理设备仍由主输出占用。
func (o *deviceOutput) endMediaBorrow() {
	o.manager.mu.Lock()
	defer o.manager.mu.Unlock()
	close(o.borrowed)
	o.borrowed = nil
}

func (o *deviceOutput) returnMember() {
	o.cancel()
	close(o.borrowed)
}

func (s *Service) slimMember(ctx context.Context, leader *deviceOutput, member zones.GroupMember, rejoin bool) (slimproto.MemberLease, error) {
	o, err := s.borrowMember(ctx, leader, member, rejoin)
	if err != nil {
		return slimproto.MemberLease{}, err
	}
	return slimproto.MemberLease{Player: o.device.slimPlayer, Done: o.ctx.Done(), Release: o.returnMember}, nil
}

func (m *outputManager) finishMembers(leader *deviceOutput) {
	m.mu.Lock()
	var children []*deviceOutput
	for _, o := range m.owners {
		if o.leader == leader {
			o.cancel()
			children = append(children, o)
		}
	}
	m.mu.Unlock()
	for _, o := range children {
		<-o.done
	}
}
