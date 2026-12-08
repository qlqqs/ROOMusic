package fakerenderer

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/qlqq/roomusic/backend/internal/devices/sonos"
)

// 每个 Household 实例是独立系统，房间各自有 HTTP 端口、描述地址和播放状态。
type Household struct {
	delegateMu sync.Mutex
	ID         string
	mu         sync.Mutex
	rooms      map[string]*fakeRoom
}

type SonosRoom struct {
	DisableSetNext bool   `json:"disable_set_next"`
	UUID           string `json:"uuid"`
	Name           string `json:"name"`
	Model          string `json:"model"`
	ModelNumber    string `json:"model_number"`
	Generation     string `json:"generation"`
	AirPlayID      string `json:"airplay_id"`
	Invisible      bool   `json:"invisible"`
	Bridge         bool   `json:"bridge"`
	StereoOf       string `json:"stereo_of"`
	SatelliteOf    string `json:"satellite_of"`
	Coordinator    string `json:"coordinator"`
}

type fakeRoom struct {
	SonosRoom
	renderer *Renderer
	location string
}

func (h *Household) register(config SonosRoom, renderer *Renderer) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ID == "" || config.UUID == "" || config.Name == "" {
		return errors.New("Sonos 家庭、UUID 和房间名不能为空")
	}
	if h.rooms == nil {
		h.rooms = map[string]*fakeRoom{}
	}
	if _, ok := h.rooms[config.UUID]; ok {
		return fmt.Errorf("重复房间 %s", config.UUID)
	}
	if config.StereoOf != "" {
		config.Invisible = true
		config.Coordinator = config.StereoOf
	}
	if config.Coordinator == "" {
		config.Coordinator = config.UUID
	}
	h.rooms[config.UUID] = &fakeRoom{SonosRoom: config, renderer: renderer}
	return nil
}

func (h *Household) setLocation(uuid, location string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if room := h.rooms[uuid]; room != nil {
		room.location = location
	}
}

func (h *Household) zoneGroupState() (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	type state struct {
		XMLName xml.Name          `xml:"ZoneGroupState"`
		Groups  []sonos.ZoneGroup `xml:"ZoneGroups>ZoneGroup"`
	}
	var result state
	ids := make([]string, 0, len(h.rooms))
	for id := range h.rooms {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	groups := map[string]int{}
	satellites := map[string][]sonos.Room{}
	member := func(r *fakeRoom) sonos.Room {
		return sonos.Room{UUID: r.UUID, Name: r.Name, Invisible: sonos.Flag(r.Invisible), Bridge: sonos.Flag(r.Bridge), Location: r.location}
	}
	for _, id := range ids {
		r := h.rooms[id]
		if r.SatelliteOf != "" {
			satellites[r.SatelliteOf] = append(satellites[r.SatelliteOf], member(r))
		}
	}
	for _, id := range ids {
		r := h.rooms[id]
		if r.SatelliteOf != "" {
			continue
		}
		i, ok := groups[r.Coordinator]
		if !ok {
			i = len(result.Groups)
			groups[r.Coordinator] = i
			result.Groups = append(result.Groups, sonos.ZoneGroup{ID: r.Coordinator + ":1", Coordinator: r.Coordinator})
		}
		m := member(r)
		m.Satellites = satellites[r.UUID]
		result.Groups[i].Members = append(result.Groups[i].Members, m)
	}
	raw, err := xml.Marshal(result)
	return string(raw), err
}

// Regroup 模拟官方应用把指定房间移到协调者的组，协调者迁走时其余房间独立。
func (h *Household) Regroup(room, coordinator string) error {
	h.mu.Lock()
	from := h.rooms[room]
	h.mu.Unlock()
	if from == nil {
		return errors.New("房间不存在")
	}
	r := from.renderer
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := h.move(room, coordinator); err != nil {
		return err
	}
	if coordinator != room {
		r.resetURILocked("x-rincon:"+coordinator, "")
	} else if strings.HasPrefix(r.state.URI, "x-rincon:") {
		r.resetURILocked("", "")
	}
	return nil
}
func (h *Household) move(room, coordinator string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	from, to := h.rooms[room], h.rooms[coordinator]
	if from == nil || to == nil || from.Invisible || to.Invisible || from.Bridge || to.Bridge || from.SatelliteOf != "" || to.SatelliteOf != "" {
		return errors.New("需要同一家庭的可见房间")
	}
	target := to.Coordinator
	if room == coordinator {
		target = room
	} else if target == from.Coordinator {
		return nil
	}
	if from.Coordinator == room {
		for _, r := range h.rooms {
			if r.Coordinator == room {
				r.Coordinator = r.UUID
			}
		}
	}
	from.Coordinator = target
	for _, r := range h.rooms {
		if primary := h.rooms[r.StereoOf]; primary != nil {
			r.Coordinator = primary.Coordinator
		}
	}
	return nil
}

func (r *Renderer) regroup(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Coordinator string `json:"coordinator"`
	}
	if json.NewDecoder(req.Body).Decode(&body) != nil || r.household.Regroup(r.room.UUID, body.Coordinator) != nil {
		http.Error(w, "无效的协调者", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// 交接协调者时保留其余房间的媒体、下一曲及当前播放头。
func (h *Household) delegate(from *Renderer, id string) bool {
	h.delegateMu.Lock()
	defer h.delegateMu.Unlock()
	h.mu.Lock()
	target := h.rooms[id]
	h.mu.Unlock()
	if target == nil || target.renderer == from {
		return false
	}
	to := target.renderer
	from.mu.Lock()
	defer from.mu.Unlock()
	to.mu.Lock()
	defer to.mu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	leader := from.room.UUID
	if from.closed || to.closed || h.rooms[leader].Coordinator != leader || target.Coordinator != leader || target.Invisible || target.Bridge || target.SatelliteOf != "" {
		return false
	}
	for _, room := range h.rooms {
		if room.Coordinator == leader && room.UUID != leader && room.StereoOf != leader {
			room.Coordinator = id
		}
	}
	to.resetURILocked(from.state.URI, from.state.Metadata)
	to.state.NextURI, to.nextMetadata = from.state.NextURI, from.nextMetadata
	to.elapsed = from.elapsedLocked()
	if from.state.TransportState == "PLAYING" {
		to.playLocked()
	} else {
		to.state.TransportState = from.state.TransportState
	}
	from.resetURILocked("", "")
	return true
}
