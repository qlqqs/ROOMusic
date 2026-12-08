package lan

import (
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

var ErrDisabled = i18n.NewError(i18n.T("局域网设备开关已关闭", "LAN devices are disabled"))

type ManualDevice struct {
	UDN, Address string
}

// DeviceKind 按设备持久标识的前缀区分协议，已有的 UPnP UDN 沿用默认类型。
func DeviceKind(udn string) string {
	if strings.HasPrefix(udn, "sonos:") {
		return "sonos"
	}
	if strings.HasPrefix(udn, "slim:") {
		return "slimproto"
	}
	if strings.HasPrefix(udn, "airplay:") {
		return "airplay"
	}
	if strings.HasPrefix(udn, "cast:") {
		return "cast"
	}
	return "upnp"
}

// DiscoveryProtocol 返回负责该设备公告和生命周期的协议。
func DiscoveryProtocol(udn string) string {
	kind := DeviceKind(udn)
	if kind == "sonos" {
		return "upnp"
	}
	return kind
}
