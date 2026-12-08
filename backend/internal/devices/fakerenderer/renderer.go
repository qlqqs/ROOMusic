package fakerenderer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/lan"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type Options struct {
	Household *Household
	Sonos     *SonosRoom
	Name      string
	UDN       string
	RelTime   string
}

type StreamRequest struct {
	Method string `json:"method"`
	Range  string `json:"range,omitempty"`
	Status int    `json:"status"`
}
type PlayedTrack struct {
	URI      string          `json:"uri"`
	Requests []StreamRequest `json:"requests"`
	Frames   int64           `json:"frames"`
}
type State struct {
	Tracks         []PlayedTrack `json:"tracks,omitempty"`
	NextURI        string        `json:"next_uri,omitempty"`
	UDN            string        `json:"udn"`
	Name           string        `json:"name"`
	URI            string        `json:"uri"`
	Metadata       string        `json:"metadata"`
	TransportState string        `json:"transport_state"`
	Volume         int           `json:"volume"`
	RelTime        string        `json:"rel_time"`
	BytesRead      int64         `json:"bytes_read"`
	SampleRate     int           `json:"sample_rate"`
	BitDepth       int           `json:"bit_depth"`
}

type Renderer struct {
	household    *Household
	room         *SonosRoom
	mu           sync.Mutex
	state        State
	nextMetadata string
	zeroTime     bool
	client       *http.Client
	started      time.Time
	elapsed      time.Duration
	cancel       context.CancelFunc
	changed      chan struct{}
	pulls        sync.WaitGroup
	closed       bool
}

func New(opts Options) (*Renderer, error) {
	if opts.RelTime != "" && opts.RelTime != "normal" && opts.RelTime != "zero" {
		return nil, fmt.Errorf("rel-time 应为 normal 或 zero")
	}
	if opts.Sonos != nil {
		if opts.Household == nil {
			return nil, fmt.Errorf("缺少 Sonos 家庭")
		}
		opts.UDN, opts.Name = "uuid:"+opts.Sonos.UUID, opts.Sonos.Name
	}
	if opts.UDN == "" {
		opts.UDN = "uuid:" + uuid.New()
	}
	if opts.Name == "" {
		opts.Name = "ROOMusic 假渲染器"
	}
	r := &Renderer{household: opts.Household, room: opts.Sonos, state: State{UDN: opts.UDN, Name: opts.Name, TransportState: "STOPPED", Volume: 50},
		zeroTime: opts.RelTime == "zero", client: lan.NewStreamClient(), changed: make(chan struct{})}
	if opts.Sonos != nil {
		if err := opts.Household.register(*opts.Sonos, r); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *Renderer) Close() {
	r.mu.Lock()
	if !r.closed && r.room != nil {
		r.household.mu.Lock()
		delete(r.household.rooms, r.room.UUID)
		r.household.mu.Unlock()
	}
	r.closed = true
	r.stopLocked()
	r.mu.Unlock()
	r.pulls.Wait()
	r.client.CloseIdleConnections()
}

func (r *Renderer) Handler() http.Handler {
	mux := http.NewServeMux()
	if r.room != nil {
		mux.HandleFunc("PUT /_fake/group", r.regroup)
		mux.HandleFunc("GET /status/zp", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/xml")
			fmt.Fprint(w, "<ZPInfo>")
			xmlField(w, "SWGen", strings.TrimPrefix(r.room.Generation, "S"))
			fmt.Fprint(w, "</ZPInfo>")
		})
	}
	mux.HandleFunc("GET /description.xml", r.description)
	mux.HandleFunc("GET /scpd/{service}", r.scpd)
	mux.HandleFunc("POST /control/{service}", r.soap)
	mux.HandleFunc("GET /_fake/state", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(r.State())
	})
	return mux
}

func (r *Renderer) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.state
	s.RelTime = r.relTimeLocked()
	s.Tracks = slices.Clone(s.Tracks)
	for i := range s.Tracks {
		s.Tracks[i].Requests = slices.Clone(s.Tracks[i].Requests)
	}
	return s
}

func (r *Renderer) elapsedLocked() time.Duration {
	if r.started.IsZero() {
		return r.elapsed
	}
	return r.elapsed + time.Since(r.started)
}

func (r *Renderer) relTimeLocked() string {
	s := int(r.elapsedLocked() / time.Second)
	if r.zeroTime {
		s = 0
	}
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

func (r *Renderer) signalLocked() { close(r.changed); r.changed = make(chan struct{}) }

func (r *Renderer) stopLocked() {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	r.started = time.Time{}
	r.elapsed = 0
	r.state.TransportState = "STOPPED"
	r.signalLocked()
}

type actionError struct {
	code        int
	description string
}

func (r *Renderer) act(action string, args map[string]string) (map[string]string, *actionError) {
	if action == "DelegateGroupCoordinationTo" && args["InstanceID"] == "0" {
		if args["RejoinGroup"] != "0" || !r.household.delegate(r, args["NewCoordinator"]) {
			return nil, &actionError{402, "Invalid Args"}
		}
		return nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, &actionError{501, "Action Failed"}
	}
	switch action {
	case "GetZoneGroupState":
		state, err := r.household.zoneGroupState()
		if err != nil {
			return nil, &actionError{501, "Action Failed"}
		}
		return map[string]string{"ZoneGroupState": state}, nil
	case "GetHouseholdID":
		return map[string]string{"CurrentHouseholdID": r.household.ID}, nil
	}
	if action != "GetProtocolInfo" && args["InstanceID"] != "0" {
		return nil, &actionError{718, "Invalid InstanceID"}
	}
	switch action {
	case "BecomeCoordinatorOfStandaloneGroup":
		if err := r.household.move(r.room.UUID, r.room.UUID); err != nil {
			return nil, &actionError{402, "Invalid Args"}
		}
		r.resetURILocked("", "")
	case "SetNextAVTransportURI":
		if r.room.DisableSetNext {
			return nil, &actionError{401, "Invalid Action"}
		}
		if args["NextURI"] != "" && !lan.ValidStreamURI(args["NextURI"]) {
			return nil, &actionError{402, "Invalid Args"}
		}
		r.state.NextURI, r.nextMetadata = args["NextURI"], args["NextURIMetaData"]
	case "SetAVTransportURI":
		uri := args["CurrentURI"]
		if id, join := strings.CutPrefix(uri, "x-rincon:"); join && r.room != nil {
			if err := r.household.move(r.room.UUID, id); err != nil {
				return nil, &actionError{402, "Invalid Args"}
			}
		} else if !lan.ValidStreamURI(uri) {
			return nil, &actionError{402, "Invalid Args"}
		}
		r.resetURILocked(uri, args["CurrentURIMetaData"])
	case "Play":
		if args["Speed"] != "1" {
			return nil, &actionError{717, "Play Speed Not Supported"}
		}
		if r.state.URI == "" || strings.HasPrefix(r.state.URI, "x-rincon:") {
			return nil, &actionError{701, "Transition Not Available"}
		}
		if r.state.TransportState == "PLAYING" {
			return nil, nil
		}
		if r.cancel == nil && r.state.TransportState == "STOPPED" {
			r.elapsed = 0
		}
		r.playLocked()
	case "Pause":
		if r.state.TransportState != "PLAYING" {
			return nil, &actionError{701, "Transition Not Available"}
		}
		r.elapsed = r.elapsedLocked()
		r.started = time.Time{}
		r.state.TransportState = "PAUSED_PLAYBACK"
		r.signalLocked()
	case "Stop":
		r.stopLocked()
	case "GetTransportInfo":
		return map[string]string{"CurrentTransportState": r.state.TransportState, "CurrentTransportStatus": "OK", "CurrentSpeed": "1"}, nil
	case "GetPositionInfo":
		pos := r.relTimeLocked()
		return map[string]string{"Track": "1", "TrackDuration": "00:00:00", "TrackMetaData": r.state.Metadata, "TrackURI": r.state.URI, "RelTime": pos, "AbsTime": pos, "RelCount": "2147483647", "AbsCount": "2147483647"}, nil
	case "GetVolume", "SetVolume":
		if args["Channel"] != "Master" {
			return nil, &actionError{402, "Invalid Args"}
		}
		if action == "GetVolume" {
			return map[string]string{"CurrentVolume": strconv.Itoa(r.state.Volume)}, nil
		}
		volume, err := strconv.Atoi(args["DesiredVolume"])
		if err != nil || volume < 0 || volume > 100 {
			return nil, &actionError{402, "Invalid Args"}
		}
		r.state.Volume = volume
	case "GetProtocolInfo":
		return map[string]string{"Source": "", "Sink": "http-get:*:audio/flac:*,http-get:*:audio/wav:*"}, nil
	default:
		return nil, &actionError{401, "Invalid Action"}
	}
	return nil, nil
}

func (r *Renderer) resetURILocked(uri, meta string) {
	r.stopLocked()
	r.state.URI, r.state.Metadata = uri, meta
	r.state.NextURI, r.nextMetadata = "", ""
	r.state.BytesRead, r.state.SampleRate, r.state.BitDepth = 0, 0, 0
}

func (r *Renderer) playLocked() {
	r.state.TransportState = "PLAYING"
	r.started = time.Now()
	r.signalLocked()
	if r.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.state.BytesRead = 0
	track := -1
	if r.room != nil {
		track = len(r.state.Tracks)
		r.state.Tracks = append(r.state.Tracks, PlayedTrack{URI: r.state.URI})
	}
	r.pulls.Add(1)
	go r.pull(ctx, r.state.URI, track)
}
