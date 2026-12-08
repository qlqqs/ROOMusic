package devices

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/devices/upnp"
)

type upnpRegistry struct{ *upnp.Registry }

func upnpDevice(d upnp.Device) Device {
	caps := Capabilities{AudioCapabilities: d.Capabilities}
	if d.Sonos != nil {
		caps.Sonos = &SonosInfo{}
		if d.Sonos.Generation != "" {
			caps.Sonos.Generation = &d.Sonos.Generation
		}
	}
	return Device{
		Kind: d.Kind, UDN: d.UDN, Name: d.Name, Model: d.Model, Address: d.Address, LocalAddress: d.LocalAddress,
		Capabilities: caps, initialVolume: d.InitialVolume, renderer: d,
	}
}

func upnpEntry(row upnp.Entry) Entry {
	return Entry{Device: upnpDevice(row.Device), Online: row.Online, Manual: row.Manual}
}

func (r upnpRegistry) List() []Entry {
	rows := r.Registry.List()
	items := make([]Entry, 0, len(rows))
	for _, row := range rows {
		items = append(items, upnpEntry(row))
	}
	return items
}

func (r upnpRegistry) Lookup(key string) (Entry, bool) {
	row, ok := r.Registry.Lookup(key)
	if !ok {
		return Entry{}, false
	}
	return upnpEntry(row), true
}

func (r upnpRegistry) Probe(ctx context.Context, address string) (Device, error) {
	d, err := r.Registry.Probe(ctx, address)
	if err != nil {
		return Device{}, err
	}
	return upnpDevice(d), nil
}

func (r upnpRegistry) Remember(d Device) { r.Registry.Remember(d.renderer) }
