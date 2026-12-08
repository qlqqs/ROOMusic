package zones

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"time"
)

// MergeSonosZones 和别名、授权共用调用者的事务。先锁定原区，再按账号选择保留者。
func MergeSonosZones(ctx context.Context, tx *sql.Tx, physical, upnp string, keys []string) error {
	if _, err := tx.ExecContext(ctx, `SELECT d.id FROM playback_devices d JOIN playback_zones z ON z.device_id=d.id
		WHERE d.external_id=ANY($1) AND NOT z.archived ORDER BY d.id FOR UPDATE OF d,z`, keys); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT d.user_id,d.id,z.id,d.external_id
		FROM playback_devices d JOIN playback_zones z ON z.device_id=d.id
		WHERE d.external_id=ANY($1) AND NOT z.archived
		ORDER BY d.user_id,z.last_played_at DESC NULLS LAST,z.position_saved_at DESC,d.id`, keys)
	if err != nil {
		return err
	}
	var candidates []sonosCandidate
	for rows.Next() {
		var r sonosCandidate
		if err := rows.Scan(&r.user, &r.device, &r.zone, &r.key); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for len(candidates) > 0 {
		keep := candidates[0]
		candidates = candidates[1:]
		var archived []sonosCandidate
		for len(candidates) > 0 && candidates[0].user == keep.user {
			old := candidates[0]
			archived = append(archived, old)
			candidates = candidates[1:]
			if _, err := tx.ExecContext(ctx, `UPDATE playback_zones SET archived=true WHERE id=$1`, old.zone); err != nil {
				return err
			}
			if old.key == physical {
				if _, err := tx.ExecContext(ctx, `UPDATE playback_devices SET kind='upnp',external_id=$2 WHERE id=$1`, old.device, upnp); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE subsonic_jukebox_settings SET jukebox_zone_id=$2 WHERE jukebox_zone_id=$1`, old.zone, keep.zone); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE playback_devices SET kind='sonos',external_id=$2 WHERE id=$1`, keep.device, physical); err != nil {
			return err
		}
		if err := mergeSonosGroups(ctx, tx, keep, archived); err != nil {
			return err
		}
	}
	return nil
}

type sonosCandidate struct{ user, device, zone, key string }
type sonosEdge struct {
	leader, member string
	ordinal        int
	confirmed      bool
	created        time.Time
}

// 保持无关边和保留区原有的关系优先级，最后考虑归档区的边。
// 每接纳一条边就检查整组协议、单亲、主从互斥和八台上限。
func mergeSonosGroups(ctx context.Context, tx *sql.Tx, keep sonosCandidate, archived []sonosCandidate) error {
	rows, err := tx.QueryContext(ctx, `SELECT g.leader_zone_id,z.device_id,g.device_id,g.ordinal,g.sonos_confirmed,g.created_at
    FROM playback_group_members g JOIN playback_zones z ON z.id=g.leader_zone_id
    WHERE g.user_id=$1 ORDER BY g.ordinal,g.created_at,g.device_id FOR UPDATE OF g`, keep.user)
	if err != nil {
		return err
	}
	var edges []sonosEdge
	leaders := map[string]string{}
	for rows.Next() {
		var e sonosEdge
		var id string
		if err := rows.Scan(&e.leader, &id, &e.member, &e.ordinal, &e.confirmed, &e.created); err != nil {
			rows.Close()
			return err
		}
		leaders[e.leader] = id
		edges = append(edges, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(edges) == 0 {
		return nil
	}
	var state UserState
	if err := loadDevices(ctx, tx, keep.user, &state); err != nil {
		return err
	}
	devices := map[string]PersistedDevice{}
	for _, d := range state.Devices {
		devices[d.DeviceID] = d
	}
	leaders[keep.zone] = keep.device
	oldDevices, oldZones := map[string]bool{}, map[string]bool{}
	for _, old := range archived {
		oldDevices[old.device] = true
		oldZones[old.zone] = true
	}
	priority := func(e sonosEdge) int {
		if oldDevices[e.member] || oldZones[e.leader] {
			return 2
		}
		if e.leader == keep.zone || e.member == keep.device {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(edges, func(a, b sonosEdge) int { return cmp.Compare(priority(a), priority(b)) })
	parent := map[string]bool{}
	children := map[string][]groupSlot{}
	updated := map[string]sonosEdge{}
	affected := map[string]bool{}
	for _, orig := range edges {
		e := orig
		if oldDevices[e.member] {
			e.member = keep.device
		}
		if oldZones[e.leader] {
			e.leader = keep.zone
		}
		leader := leaders[e.leader]
		if priority(orig) > 0 {
			affected[e.leader] = true
			affected[orig.leader] = true
		}
		slots := children[leader]
		if leader == e.member || parent[leader] || parent[e.member] || len(children[e.member]) > 0 || len(slots) >= maxGroupDevices-1 {
			continue
		}
		slots = append(slots, groupSlot{capability: devices[e.member].groupCapability()})
		z := zoneRuntime{device: devices[leader]}
		if priority(orig) != 0 && z.protocolFor(slots) == "" {
			continue
		}
		children[leader] = slots
		parent[e.member] = true
		e.ordinal = len(slots)
		updated[orig.member] = e
	}
	var insert []sonosEdge
	for _, orig := range edges {
		e, ok := updated[orig.member]
		if !affected[orig.leader] || ok && e == orig {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM playback_group_members WHERE user_id=$1 AND device_id=$2", keep.user, orig.member); err != nil {
			return err
		}
		if ok {
			insert = append(insert, e)
		}
	}
	for _, e := range insert {
		if _, err := tx.ExecContext(ctx, `INSERT INTO playback_group_members(user_id,leader_zone_id,device_id,ordinal,sonos_confirmed,created_at) VALUES($1,$2,$3,$4,$5,$6)`, keep.user, e.leader, e.member, e.ordinal, e.confirmed, e.created); err != nil {
			return err
		}
	}
	return nil
}

// 用户可能已加载过旧区。在下一次可见性投影前按事务提交后的身份修正内存，保留其他设备的输出会话。
func (s *Service) refreshSonosIdentities(ctx context.Context, userID string, u *userRuntime) error {
	if len(u.order) == 0 {
		return nil
	}
	unlock := lockGroupZones(u.order)
	defer unlock()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state UserState
	if err := loadDevices(ctx, tx, userID, &state); err != nil {
		return err
	}
	if err := loadGroupMembers(ctx, tx, userID, &state); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	current := make(map[string]PersistedDevice, len(state.Devices))
	for _, d := range state.Devices {
		current[d.DeviceID] = d
	}
	for _, z := range u.order {
		id := z.device.DeviceID
		d, ok := current[id]
		if !ok {
			z.deleted = true
			delete(u.devices, id)
			delete(u.zones, z.persisted.ZoneID)
			if z.managedVisible {
				s.publish(userID, "device_removed", map[string]string{"device_id": id, "zone_id": z.persisted.ZoneID})
			}
		} else if z.device.ExternalID != d.ExternalID {
			if z.effectiveProtocol == "" {
				z.effectiveProtocol = z.outputProtocol()
			}
			if z.managedVisible {
				s.publish(userID, "device_removed", map[string]string{"device_id": id, "zone_id": z.persisted.ZoneID})
			}
			z.device.Kind, z.device.ExternalID = d.Kind, d.ExternalID
			z.device.sonosAirPlay = d.sonosAirPlay
			z.device.household, z.device.airplayRate, z.device.airplayBits = d.household, d.airplayRate, d.airplayBits
			z.managedVisible = false
		}
	}
	u.order = slices.DeleteFunc(u.order, func(z *zoneRuntime) bool { return z.deleted })
	memberOf := map[string]string{}
	for zone, ids := range state.GroupMembers {
		for _, id := range ids {
			memberOf[id] = zone
		}
	}
	for _, z := range u.order {
		ids := state.GroupMembers[z.persisted.ZoneID]
		previous := map[string]groupSlot{}
		for _, slot := range z.group {
			previous[slot.DeviceID] = slot
		}
		var slots []groupSlot
		for _, id := range ids {
			slot, ok := previous[id]
			if !ok {
				slot = groupSlot{GroupMemberState: GroupMemberState{id, "waiting"}, capability: u.devices[id].device.groupCapability(), maxSampleRate: u.devices[id].device.MaxSampleRate}
			}
			slot.capability = u.devices[id].device.groupCapability()
			slot.confirmed = state.confirmed[id]
			slots = append(slots, slot)
		}
		if !slices.Equal(z.group, slots) || z.effectiveProtocol != "" && z.effectiveProtocol != z.protocolFor(slots) {
			tracks, err := s.loadSummaries(ctx, z.persisted.Queue.Entries)
			if err != nil {
				return err
			}
			if err := s.changeRoster(ctx, userID, u, z, slots, tracks, nil); err != nil {
				return err
			}
			if z.visible() {
				s.publishDevice(userID, deviceOf(z))
				s.publishZone(userID, s.zoneOf(z, tracks))
			}
		}
	}
	for _, z := range u.order {
		leader := memberOf[z.device.DeviceID]
		protocol := ""
		if leader != "" {
			protocol = u.zones[leader].outputProtocol()
		}
		s.setMemberRole(userID, z, leader, protocol)
	}
	return nil
}
