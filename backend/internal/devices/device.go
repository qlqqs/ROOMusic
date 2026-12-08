// Package devices 协调局域网设备的发现、授权与播放区占用。
package devices

import (
	"context"
	"sync"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/lan"
	"github.com/qlqq/roomusic/backend/internal/devices/slimproto"
	"github.com/qlqq/roomusic/backend/internal/devices/upnp"
)

type Capabilities struct {
	Sonos     *SonosInfo     `json:"sonos,omitempty"`
	SlimProto *SlimProtoInfo `json:"slimproto,omitempty"`
	AirPlay   *airplay.Info  `json:"airplay"`
	lan.AudioCapabilities
}

type Device struct {
	Kind         string       `json:"kind"`
	UDN          string       `json:"udn"`
	Name         string       `json:"name"`
	Model        string       `json:"model"`
	Address      string       `json:"address"`
	LocalAddress string       `json:"-"`
	Capabilities Capabilities `json:"capabilities"`

	aliases       []string
	airplayKey    string
	airplayFormat *DeviceFormat
	airplayModel  string
	slimPlayer    *slimproto.Player
	initialVolume *float64
	renderer      upnp.Device
}

type Entry struct {
	Device
	Online bool `json:"online"`
	Manual bool `json:"manual"`
}

// 各协议共享手动登记、成员授权和物理占用，注册表各自管理网络发现。
type deviceRegistry interface {
	Start(context.Context, []lan.ManualDevice) error
	Stop()
	List() []Entry
	Lookup(string) (Entry, bool)
	Probe(context.Context, string) (Device, error)
	Remember(Device)
	Forget(string)
}

type protocol struct {
	probes   sync.WaitGroup
	registry deviceRegistry
	ctx      context.Context
	cancel   context.CancelFunc
}
