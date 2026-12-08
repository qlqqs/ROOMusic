package zones

// 同家庭的 Sonos 优先交由播放器同步；其余成员必须都支持 AirPlay。
type groupCapability struct {
	kind, household          string
	sonosAirPlay             bool
	airplayRate, airplayBits int
}

func (d *PersistedDevice) applyGroupCapabilities(item ManagedDevice) {
	d.household = item.Household
	d.sonosAirPlay = item.SonosAirPlay
	d.airplayRate, d.airplayBits = 0, 0
	if item.SonosAirPlay {
		d.airplayRate, d.airplayBits = item.AirPlayRate, item.AirPlayBits
	}
}
func (d PersistedDevice) groupCapability() groupCapability {
	c := groupCapability{kind: GroupProtocol(d.Kind), household: d.household, sonosAirPlay: d.sonosAirPlay, airplayRate: d.airplayRate, airplayBits: d.airplayBits}
	if d.Kind == "airplay" {
		for _, f := range d.Capabilities.StreamFormats {
			if f.Codec == "alac" && f.MaxBitDepth != nil && f.MaxSampleRate != nil {
				c.airplayRate, c.airplayBits = *f.MaxSampleRate, *f.MaxBitDepth
				break
			}
		}
	}
	return c
}
func (c groupCapability) protocols() []string {
	if c.kind == "" {
		return []string{}
	}
	if c.kind == "sonos" && c.supportsAirPlay() {
		return []string{"sonos", "airplay"}
	}
	return []string{c.kind}
}
func (c groupCapability) supportsAirPlay() bool {
	return c.kind == "airplay" || c.kind == "sonos" && c.sonosAirPlay
}
func (z *zoneRuntime) protocolFor(slots []groupSlot) string {
	c := z.device.groupCapability()
	native, airplay, slim := c.kind == "sonos", c.supportsAirPlay(), c.kind == "slimproto"
	for _, s := range slots {
		m := s.capability
		native = native && m.kind == "sonos" && c.household != "" && c.household == m.household
		airplay = airplay && m.supportsAirPlay()
		slim = slim && m.kind == "slimproto"
	}
	switch {
	case native:
		return "sonos"
	case airplay:
		return "airplay"
	case slim:
		return "slimproto"
	}
	return ""
}
func (z *zoneRuntime) outputProtocol() string { return z.protocolFor(z.group) }
func (z *zoneRuntime) protocolAfter(member *zoneRuntime, add bool) string {
	slots := make([]groupSlot, 0, len(z.group)+1)
	for _, m := range z.group {
		if m.DeviceID != member.device.DeviceID {
			slots = append(slots, m)
		}
	}
	if add {
		slots = append(slots, groupSlot{capability: member.device.groupCapability()})
	}
	return z.protocolFor(slots)
}
func (z *zoneRuntime) allowsSyncDelay() bool {
	if z.device.Kind == "sonos" {
		return z.memberProtocol == "airplay" || z.outputProtocol() == "airplay"
	}
	return GroupProtocol(z.device.Kind) != ""
}

func (s *Service) ManagedOutputProtocol(userID, sessionID string) string {
	out, err := s.findOutput(userID, sessionID)
	if err != nil {
		return ""
	}
	z := out.zone
	z.mu.Lock()
	defer z.mu.Unlock()
	if outputError(out) != nil {
		return ""
	}
	return z.outputProtocol()
}
