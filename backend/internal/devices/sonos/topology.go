// Package sonos 定义播放器描述和家庭拓扑的协议字段。
package sonos

const ZonePlayerTarget = "urn:schemas-upnp-org:device:ZonePlayer:1"
const TopologyService = "ZoneGroupTopology"
const PropertiesService = "DeviceProperties"

type ZoneGroup struct {
	ID          string `xml:"ID,attr"`
	Coordinator string `xml:"Coordinator,attr"`
	Members     []Room `xml:"ZoneGroupMember"`
}

// Flag 使用 Sonos 拓扑中的 0/1 布尔属性。
type Flag bool

func (f Flag) MarshalText() ([]byte, error) {
	if f {
		return []byte("1"), nil
	}
	return []byte("0"), nil
}

type Room struct {
	UUID       string `xml:"UUID,attr"`
	Name       string `xml:"ZoneName,attr"`
	Location   string `xml:"Location,attr"`
	Invisible  Flag   `xml:"Invisible,attr,omitempty"`
	Bridge     Flag   `xml:"IsZoneBridge,attr,omitempty"`
	Satellites []Room `xml:"Satellite"`
}
