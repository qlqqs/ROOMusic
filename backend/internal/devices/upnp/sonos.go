package upnp

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/sonos"
)

const (
	topologyService   = sonos.TopologyService
	propertiesService = sonos.PropertiesService
	zonePlayerTarget  = sonos.ZonePlayerTarget
)

type SonosDevice struct {
	UUID, RendererUDN, Manufacturer, ModelNumber string
	Generation, Household, IPv4                  string
	Visible                                      bool
	Topology                                     ZoneGroupState
}

type ZoneGroupState struct {
	Household string
	Groups    []sonos.ZoneGroup
}

// GetZoneGroupState 同时接受旧固件的 ZoneGroups 根和新版外层 ZoneGroupState。
func (d Device) GetZoneGroupState(ctx context.Context) (ZoneGroupState, error) {
	res, err := d.invoke(ctx, topologyService, "GetZoneGroupState")
	if err != nil {
		return ZoneGroupState{}, err
	}
	decoder := xml.NewDecoder(strings.NewReader(res.field("ZoneGroupState")))
	var state ZoneGroupState
	if d.Sonos != nil {
		state.Household = d.Sonos.Household
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ZoneGroupState{}, err
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "ZoneGroup" {
			var group sonos.ZoneGroup
			if err := decoder.DecodeElement(&group, &start); err != nil {
				return ZoneGroupState{}, err
			}
			state.Groups = append(state.Groups, group)
		}
	}
	if len(state.Groups) == 0 {
		return state, errors.New("Sonos 拓扑缺少房间组")
	}
	return state, nil
}

func (d *Device) readSonos(ctx context.Context, root describedDevice) error {
	s := &SonosDevice{UUID: strings.TrimPrefix(root.UDN, "uuid:"), RendererUDN: d.UDN, Manufacturer: root.Manufacturer, ModelNumber: root.ModelNumber, IPv4: d.peerIP.String()}
	d.Sonos, d.UDN, d.Model = s, root.UDN, root.Model
	res, err := d.invoke(ctx, propertiesService, "GetHouseholdID")
	if err != nil {
		return err
	}
	s.Household = res.field("CurrentHouseholdID")
	if s.Household == "" {
		return errors.New("Sonos 未返回家庭标识")
	}
	state, err := d.GetZoneGroupState(ctx)
	if err != nil {
		return err
	}
	s.Topology = state
	for _, group := range state.Groups {
		for _, room := range group.Members {
			if room.UUID == s.UUID {
				s.Visible = bool(!room.Invisible && !room.Bridge)
				d.Name = room.Name
			}
		}
	}
	// SWGen 由播放器状态页报告；型号相同的设备可能运行不同代际。
	endpoint := *d.services[propertiesService].control
	endpoint.Path, endpoint.RawQuery = "/status/zp", ""
	if raw, _, err := fetchDescription(ctx, &endpoint, d.peerIP); err == nil {
		var status struct {
			Generation       string `xml:"SWGen"`
			PlayerGeneration string `xml:"ZPInfo>SWGen"`
		}
		if xml.Unmarshal(raw, &status) == nil {
			generation := status.Generation
			if generation == "" {
				generation = status.PlayerGeneration
			}
			if generation == "1" || generation == "2" {
				s.Generation = "S" + generation
			}
		}
	}
	d.Capabilities.StreamFormats = []string{"flac"}
	d.Capabilities.MaxBitDepth = 16
	if s.Generation == "S2" {
		d.Capabilities.MaxBitDepth = 24
	}
	d.Capabilities.FormatDeclared = true
	return ctx.Err()
}

func (s ZoneGroupState) RoomGroup(uuid string) (sonos.ZoneGroup, bool) {
	for _, g := range s.Groups {
		for _, room := range g.Members {
			if room.UUID == uuid && !room.Invisible && !room.Bridge {
				return g, true
			}
		}
	}
	return sonos.ZoneGroup{}, false
}

func (d Device) Standalone(ctx context.Context) error {
	_, err := d.transport(ctx, "BecomeCoordinatorOfStandaloneGroup")
	return err
}
func (d Device) Delegate(ctx context.Context, to string) error {
	_, err := d.transport(ctx, "DelegateGroupCoordinationTo", arg("NewCoordinator", to), arg("RejoinGroup", "0"))
	return err
}
func (d Device) SetNextURI(ctx context.Context, uri, meta string) error {
	_, err := d.transport(ctx, "SetNextAVTransportURI", arg("NextURI", uri), arg("NextURIMetaData", meta))
	return err
}

// WaitCoordinator 等待播放器确认动作已进入整户拓扑。
func (d Device) WaitCoordinator(ctx context.Context, want string, members ...string) error {
	return d.waitTopology(ctx, func(g sonos.ZoneGroup) bool {
		if g.Coordinator != want {
			return false
		}
		for _, id := range members {
			if !slices.ContainsFunc(g.Members, func(room sonos.Room) bool { return room.UUID == id }) {
				return false
			}
		}
		return true
	})
}

func (d Device) WaitStandalone(ctx context.Context) error {
	return d.waitTopology(ctx, func(g sonos.ZoneGroup) bool {
		if g.Coordinator != d.Sonos.UUID {
			return false
		}
		for _, room := range g.Members {
			if room.UUID != d.Sonos.UUID && !room.Invisible && !room.Bridge {
				return false
			}
		}
		return true
	})
}

func (d Device) waitTopology(ctx context.Context, confirmed func(sonos.ZoneGroup) bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		s, err := d.GetZoneGroupState(ctx)
		if err != nil {
			return err
		}
		if g, ok := s.RoomGroup(d.Sonos.UUID); ok && confirmed(g) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
