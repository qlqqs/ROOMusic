package devices

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"reflect"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/sonos"
	"github.com/qlqq/roomusic/backend/internal/devices/upnp"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

type SonosInfo struct {
	Generation *string `json:"generation"`
}

type sonosAlias struct {
	Key, UPnP, AirPlay string
	Household          string
	Receiver           *airplay.Info
	Device             Device
	Hidden             bool
}

func (a sonosAlias) root() string { return "uuid:" + strings.TrimPrefix(a.Key, "sonos:") }
func (a sonosAlias) keys() []string {
	keys := []string{a.UPnP, a.root()}
	if a.AirPlay != "" {
		keys = append(keys, a.AirPlay)
	}
	return keys
}

func (s *Service) loadSonosAliases(ctx context.Context) (map[string]sonosAlias, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT sonos_key,upnp_key,COALESCE(airplay_key,''),airplay_info,device_info,hidden,household FROM sonos_device_aliases`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := map[string]sonosAlias{}
	for rows.Next() {
		var a sonosAlias
		var info, dev []byte
		if err := rows.Scan(&a.Key, &a.UPnP, &a.AirPlay, &info, &dev, &a.Hidden, &a.Household); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(dev, &a.Device); err != nil {
			return nil, err
		}
		if len(info) > 0 {
			if err := json.Unmarshal(info, &a.Receiver); err != nil {
				return nil, err
			}
		}
		items[a.Key] = a
	}
	return items, rows.Err()
}

func (s *Service) saveSonos(ctx context.Context, a sonosAlias, grantSources []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	dev, err := json.Marshal(a.Device)
	if err != nil {
		return err
	}
	info, err := json.Marshal(a.Receiver)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sonos_device_aliases(sonos_key,upnp_key,airplay_key,airplay_info,device_info,hidden,household)
		VALUES($1,$2,NULLIF($3,''),$4,$5,$6,$7) ON CONFLICT(sonos_key) DO UPDATE SET
		airplay_key=excluded.airplay_key,airplay_info=excluded.airplay_info,device_info=excluded.device_info,hidden=excluded.hidden,household=excluded.household`,
		a.Key, a.UPnP, a.AirPlay, info, dev, a.Hidden, a.Household); err != nil {
		return err
	}
	if len(grantSources) > 0 {
		keys := a.keys()
		if err := zones.MergeSonosZones(ctx, tx, a.Key, a.UPnP, append(keys, a.Key)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO upnp_device_grants(udn,user_id)
			SELECT $2,user_id FROM upnp_device_grants WHERE udn=ANY($1) ON CONFLICT DO NOTHING`, grantSources, a.Key); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(grantSources) > 0 {
		s.sonosRevision++
	}
	return nil
}

func (s *Service) occupied(keys []string) bool {
	if s.output == nil {
		return false
	}
	s.output.mu.Lock()
	defer s.output.mu.Unlock()
	for _, k := range keys {
		if _, ok := s.output.handovers[k]; ok || s.output.owners[k] != nil {
			return true
		}
	}
	return false
}

func (s *Service) airplayKey(ctx context.Context, key string) (string, error) {
	if !strings.HasPrefix(key, "sonos:") {
		return key, nil
	}
	var endpoint string
	err := s.db.QueryRowContext(ctx, `SELECT airplay_key FROM sonos_device_aliases WHERE sonos_key=$1 AND airplay_key IS NOT NULL`, key).Scan(&endpoint)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUnknownDevice
	}
	return endpoint, err
}

type discoveredRoom struct {
	ip     string
	online bool
}

func discoveryRooms(raw map[string]Entry) (map[string]discoveredRoom, map[string]bool) {
	rooms := map[string]discoveredRoom{}
	hidden := map[string]bool{}
	for _, e := range raw {
		sp := e.renderer.Sonos
		if sp == nil || !e.Online {
			continue
		}
		addHidden := func(room sonos.Room) {
			key := "sonos:" + room.UUID
			u, err := url.Parse(room.Location)
			if err == nil {
				rooms[key] = discoveredRoom{u.Hostname(), true}
			} else {
				rooms[key] = discoveredRoom{}
			}
			hidden[key] = true
		}
		for _, group := range sp.Topology.Groups {
			for _, m := range group.Members {
				if m.Invisible || m.Bridge {
					addHidden(m)
				}
				for _, sat := range m.Satellites {
					addHidden(sat)
				}
			}
		}
	}
	for _, e := range raw {
		if sp := e.renderer.Sonos; sp != nil {
			key := "sonos:" + sp.UUID
			rooms[key] = discoveredRoom{sp.IPv4, e.Online}
			delete(hidden, key)
		}
	}
	return rooms, hidden
}

// MAC 优先；同地址的候选只有在公告明确标识 Sonos 且两端匹配唯一时才使用。
func sonosMatches(raw map[string]Entry, rooms map[string]discoveredRoom, aliases map[string]sonosAlias) map[string]Entry {
	found := map[string]Entry{}
	used := map[string]bool{}
	for _, a := range aliases {
		if a.AirPlay != "" {
			used[a.AirPlay] = true
		}
	}
	ips := map[string][]Entry{}
	for _, e := range raw {
		if e.Kind != "airplay" || e.Capabilities.AirPlay == nil || used[e.UDN] {
			continue
		}
		mac := strings.ReplaceAll(strings.ToUpper(e.Capabilities.AirPlay.DeviceID), ":", "")
		key := "sonos:RINCON_" + mac + "01400"
		if _, ok := rooms[key]; ok && aliases[key].AirPlay == "" {
			found[key] = e
			continue
		}
		if e.Online && (strings.Contains(strings.ToLower(e.Model), "sonos") || strings.Contains(strings.ToLower(e.Capabilities.AirPlay.Manufacturer), "sonos")) {
			host, _, _ := net.SplitHostPort(e.Address)
			ips[host] = append(ips[host], e)
		}
	}
	byIP := map[string][]string{}
	for key, room := range rooms {
		if room.online && room.ip != "" && found[key].UDN == "" && aliases[key].AirPlay == "" {
			byIP[room.ip] = append(byIP[room.ip], key)
		}
	}
	for ip, keys := range byIP {
		if len(keys) == 1 && len(ips[ip]) == 1 {
			found[keys[0]] = ips[ip][0]
		}
	}
	return found
}

func (s *Service) physicalEntries(ctx context.Context, manual []Device) (map[string]Entry, error) {
	raw := map[string]Entry{}
	for _, p := range s.protocols {
		if p.ctx != nil {
			for _, e := range p.registry.List() {
				raw[e.UDN] = e
			}
		}
	}
	for _, d := range manual {
		e := raw[d.UDN]
		if e.Name == "" {
			e.Device = d
		}
		e.Manual = true
		raw[d.UDN] = e
	}
	if len(raw) == 0 {
		return raw, nil
	}
	aliases, err := s.loadSonosAliases(ctx)
	if err != nil {
		return nil, err
	}
	rooms, hidden := discoveryRooms(raw)
	matches := sonosMatches(raw, rooms, aliases)
	for _, d := range raw {
		sp := d.renderer.Sonos
		if sp == nil {
			continue
		}
		key := "sonos:" + sp.UUID
		a, known := aliases[key]
		if !known {
			a = sonosAlias{Key: key, UPnP: sp.RendererUDN}
		}
		receiver := raw[a.AirPlay]
		if a.AirPlay == "" {
			receiver = matches[key]
		}
		newLink := receiver.UDN != "" && a.AirPlay == ""
		if (!known || newLink) && s.occupied(append(a.keys(), key, receiver.UDN)) {
			// 首次合并延至输出释放；原先投影为子 MediaRenderer 的占用仍可寻址。
			if !known && d.UDN != sp.RendererUDN && !s.occupied([]string{d.UDN}) {
				delete(raw, d.UDN)
				d.UDN = sp.RendererUDN
				raw[d.UDN] = d
			}
			continue
		}
		old := a
		if info := receiver.Capabilities.AirPlay; info != nil && (a.Receiver == nil || a.Receiver.AirPlayAddress == "" || info.AirPlayAddress != "") {
			a.AirPlay, a.Receiver = receiver.UDN, info
		}
		a.Hidden = !sp.Visible
		a.Household = sp.Household
		a.Device = d.Device
		a.Device.Kind, a.Device.UDN = "sonos", key
		a.Device.renderer = upnp.Device{}
		a.Device.initialVolume = nil
		a.Device.LocalAddress = ""
		if !known || !reflect.DeepEqual(old, a) {
			var sources []string
			if !known {
				sources = a.keys()
			} else if newLink {
				sources = []string{a.AirPlay}
			}
			if err := s.saveSonos(ctx, a, sources); err != nil {
				return nil, err
			}
		}
		aliases[key] = a
	}
	for _, a := range aliases {
		room, rootFound := raw[a.root()]
		manualRoom := raw[a.UPnP]
		endpoint := raw[a.AirPlay]
		if !rootFound && !manualRoom.Manual && endpoint.UDN == "" {
			continue
		}
		for _, key := range a.keys() {
			delete(raw, key)
		}
		if a.Hidden {
			continue
		}
		if room.renderer.Sonos == nil {
			room.Device = a.Device
			room.Online = false
		}
		room.Kind, room.UDN = "sonos", a.Key
		room.Manual = room.Manual || manualRoom.Manual || endpoint.Manual
		room.aliases = a.keys()
		room.airplayKey = a.AirPlay
		room.airplayModel = endpoint.Model
		room.Capabilities.AirPlay = a.Receiver

		raw[a.Key] = room
	}
	for key, endpoint := range matches {
		if hidden[key] && !s.occupied([]string{endpoint.UDN}) {
			delete(raw, endpoint.UDN)
		}
	}
	return raw, nil
}
