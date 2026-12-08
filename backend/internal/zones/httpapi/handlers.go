// Package httpapi 提供播放区的鉴权、输入解码、实时与音频流交付；业务与存储由 zones 拥有。
package httpapi

import (
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

type Handlers struct {
	guard          *identity.Guard
	service        *zones.Service
	streamThrottle *identity.SourceThrottle
	streamArtwork  StreamArtwork
	pagePresence   PagePresence
}

func New(guard *identity.Guard, service *zones.Service) *Handlers {
	return &Handlers{guard: guard, service: service, streamThrottle: identity.NewSourceThrottle(service.Now)}
}

// Register 挂载本人播放区的控制、输出端与实时接口。
func (h *Handlers) Register(mux *http.ServeMux) {
	mux.HandleFunc("/sonos/streams/{token}/audio.flac", h.sonosFile)
	mux.HandleFunc("/sonos/streams", h.sonosFile)
	mux.HandleFunc("/sonos/streams/", h.sonosFile)
	mux.HandleFunc("/upnp/streams/{token}/artwork", h.upnpResource(true))
	audio := h.upnpResource(false)
	mux.HandleFunc("/upnp/streams/{token}", audio)
	mux.HandleFunc("/upnp/streams", audio)
	mux.HandleFunc("/upnp/streams/", audio)
	h.route(mux, "GET /api/v1/me/playback", false, h.snapshot)
	h.route(mux, "GET /api/v1/me/playback/events", false, h.events)
	h.route(mux, "HEAD /api/v1/me/playback/events", false, h.rejectStreamHead)
	h.route(mux, "GET /api/v1/me/playback/zones/{zone_id}/streams/{seq}", false, h.stream)
	h.route(mux, "HEAD /api/v1/me/playback/zones/{zone_id}/streams/{seq}", false, h.rejectStreamHead)
	h.route(mux, "GET /api/v1/me/playback/zones/{zone_id}/streams/{seq}/{file}", false, h.hlsMedia)
	h.route(mux, "POST /api/v1/me/playback/devices/{device_id}/output", true, h.claimOutput)
	h.route(mux, "POST /api/v1/me/playback/outputs/{session_id}/reports", true, h.reportOutput)
	h.route(mux, "POST /api/v1/me/playback/outputs/{session_id}/release", true, h.releaseOutput)
	h.route(mux, "GET /api/v1/me/playback/zones/{zone_id}/queue", false, h.queue)
	h.route(mux, "POST /api/v1/me/playback/devices", true, h.registerDevice)
	h.route(mux, "PATCH /api/v1/me/playback/devices/{device_id}", true, h.renameDevice)
	h.route(mux, "DELETE /api/v1/me/playback/devices/{device_id}", true, h.deleteDevice)
	h.route(mux, "PUT /api/v1/me/playback/devices/{device_id}/volume", true, h.setVolume)
	h.route(mux, "POST /api/v1/me/playback/devices/{device_id}/activate", true, h.activate)
	h.route(mux, "PUT /api/v1/me/playback/devices/{device_id}/sample-rate", true, h.sampleRate)
	h.route(mux, "POST /api/v1/me/playback/zones/{zone_id}/group/members", true, h.addGroupMember)
	h.route(mux, "DELETE /api/v1/me/playback/zones/{zone_id}/group/members/{device_id}", true, h.removeGroupMember)
	h.route(mux, "PUT /api/v1/me/playback/zones/{zone_id}/group/volume", true, h.setGroupVolume)
	h.route(mux, "PUT /api/v1/me/playback/devices/{device_id}/sync-delay", true, h.setSyncDelay)
	h.route(mux, "POST /api/v1/me/playback/zones/{zone_id}/commands", true, h.command)
}

func (h *Handlers) route(mux *http.ServeMux, pattern string, write bool, handler func(http.ResponseWriter, *http.Request, string)) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if write && !h.guard.RequireSameOrigin(w, r) {
			return
		}
		user, err := h.guard.Authenticate(r)
		if err != nil {
			h.guard.WriteUnauthenticated(w, r)
			return
		}
		handler(w, r, user.ID)
	})
}

// HEAD 只鉴权并拒绝，不订阅事件，也不消耗只能取一次的音频流。
func (h *Handlers) rejectStreamHead(w http.ResponseWriter, r *http.Request, _ string) {
	w.Header().Set("Allow", "GET")
	httpserver.WriteError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", i18n.T("请求的操作不受支持。", "The requested action is not supported."))
}

func (h *Handlers) snapshot(w http.ResponseWriter, r *http.Request, userID string) {
	result, err := h.service.Snapshot(r.Context(), userID)
	respond(w, r, http.StatusOK, result, err)
}

func (h *Handlers) queue(w http.ResponseWriter, r *http.Request, userID string) {
	zoneID, ok := pathID(w, r, "zone_id")
	if !ok {
		return
	}
	result, err := h.service.ReadQueue(r.Context(), userID, zoneID)
	respond(w, r, http.StatusOK, result, err)
}

func (h *Handlers) registerDevice(w http.ResponseWriter, r *http.Request, userID string) {
	var input zones.RegisterDeviceInput
	fields, ok := decodeInput(w, r, &input)
	if !ok {
		return
	}
	if !fields.only("name", "kind", "volume", "muted", "settings") ||
		!fields.required("name", "kind", "volume", "muted") || !validSettings(fields, false) {
		invalidInput(w, r)
		return
	}
	result, err := h.service.RegisterDevice(r.Context(), userID, input)
	respond(w, r, http.StatusCreated, result, err)
}

func (h *Handlers) renameDevice(w http.ResponseWriter, r *http.Request, userID string) {
	deviceID, ok := pathID(w, r, "device_id")
	if !ok {
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	fields, ok := decodeInput(w, r, &input)
	if !ok {
		return
	}
	if !fields.only("name") || !fields.required("name") {
		invalidInput(w, r)
		return
	}
	result, err := h.service.RenameDevice(r.Context(), userID, deviceID, input.Name)
	respond(w, r, http.StatusOK, result, err)
}

func (h *Handlers) deleteDevice(w http.ResponseWriter, r *http.Request, userID string) {
	deviceID, ok := pathID(w, r, "device_id")
	if !ok {
		return
	}
	if err := h.service.DeleteDevice(r.Context(), userID, deviceID); err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) setVolume(w http.ResponseWriter, r *http.Request, userID string) {
	deviceID, ok := pathID(w, r, "device_id")
	if !ok {
		return
	}
	var input struct {
		Volume float64 `json:"volume"`
		Muted  bool    `json:"muted"`
	}
	fields, ok := decodeInput(w, r, &input)
	if !ok {
		return
	}
	if !fields.only("volume", "muted") || !fields.required("volume", "muted") {
		invalidInput(w, r)
		return
	}
	result, err := h.service.SetVolume(r.Context(), userID, deviceID, input.Volume, input.Muted)
	respond(w, r, http.StatusOK, result, err)
}

func (h *Handlers) command(w http.ResponseWriter, r *http.Request, userID string) {
	zoneID, ok := pathID(w, r, "zone_id")
	if !ok {
		return
	}
	var input zones.Command
	fields, ok := decodeInput(w, r, &input)
	if !ok {
		return
	}
	if !validCommandFields(fields, input.Command) {
		invalidInput(w, r)
		return
	}
	result, err := h.service.Command(r.Context(), userID, zoneID, input)
	respond(w, r, http.StatusOK, result, err)
}

func respond(w http.ResponseWriter, r *http.Request, status int, result any, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, status, result)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := http.StatusServiceUnavailable, "database_unavailable", i18n.T("播放区暂时不可用。", "Playback zones are temporarily unavailable.")
	var busy *zones.DeviceBusyError
	switch {
	case errors.As(err, &busy):
		status, code, message = http.StatusConflict, "device_busy", i18n.Tf("%s 正在使用此设备。", "%s is using this device.", busy.Occupant.DisplayName)
	case errors.Is(err, zones.ErrUnsupportedProtocol):
		status, code, message = http.StatusBadRequest, "unsupported_protocol", i18n.T("不支持此输出端的协议版本。", "This output's protocol version is not supported.")
	case errors.Is(err, zones.ErrOutputSuperseded):
		status, code, message = http.StatusConflict, "output_superseded", i18n.T("输出连接已被接替。", "The output connection has been replaced.")
	case errors.Is(err, zones.ErrOutputUnknown):
		status, code, message = http.StatusNotFound, "output_unknown", i18n.T("输出连接不存在。", "Output connection not found.")
	case errors.Is(err, zones.ErrStreamGone):
		status, code, message = http.StatusGone, "stream_gone", i18n.T("音频流已失效。", "The audio stream is no longer available.")
	case errors.Is(err, zones.ErrInvalidInput):
		status, code, message = http.StatusBadRequest, "invalid_input", i18n.T("请求参数无效。", "The request parameters are invalid.")
	case errors.Is(err, zones.ErrSegmentMissing):
		status, code, message = http.StatusNotFound, "not_found", i18n.T("音频分片不存在。", "Audio segment not found.")
	case errors.Is(err, zones.ErrNotFound):
		status, code, message = http.StatusNotFound, "not_found", i18n.T("播放区或设备不存在。", "The playback zone or device was not found.")
	case errors.Is(err, zones.ErrTrackNotFound):
		status, code, message = http.StatusNotFound, "track_not_found", i18n.T("曲目不存在。", "Track not found.")
	case errors.Is(err, zones.ErrQueueFull):
		status, code, message = http.StatusConflict, "queue_full", i18n.T("队列已满。", "The queue is full.")
	case errors.Is(err, zones.ErrDevicePairingRequired):
		status, code, message = http.StatusConflict, "airplay_pairing_required", i18n.T("请先为 AirPlay 设备完成 PIN 配对。", "Complete PIN pairing for the AirPlay device first.")
	case errors.Is(err, zones.ErrClientPlayback):
		status, code, message = http.StatusConflict, "device_unsupported", zones.ErrClientPlayback.Text
	case errors.Is(err, zones.ErrPrecisionUnavailable):
		status, code, message = http.StatusConflict, "device_unsupported", zones.ErrPrecisionUnavailable.Text
	case errors.Is(err, zones.ErrDeviceUnsupported):
		status, code, message = http.StatusConflict, "device_unsupported", i18n.T("此设备的认证方式不受支持。", "This device's authentication method is not supported.")
	case errors.Is(err, zones.ErrDeviceGrouped):
		status, code, message = http.StatusConflict, "device_grouped", i18n.T("设备已加入播放组。请先将设备移出播放组。", "The device is already in a playback group. Remove it from the group first.")
	case errors.Is(err, zones.ErrGroupUnsupported):
		status, code, message = http.StatusConflict, "group_unsupported", i18n.T("当前设备或输出不支持编组。", "This device or output does not support grouping.")
	case errors.Is(err, zones.ErrGroupFull):
		status, code, message = http.StatusConflict, "group_full", i18n.T("每个播放组最多容纳 8 台设备。请先移除部分设备。", "A playback group can have up to 8 devices. Remove some devices first.")
	case errors.Is(err, zones.ErrZoneOffline):
		status, code, message = http.StatusConflict, "zone_offline", i18n.T("播放设备已离线。", "The playback device is offline.")
	case errors.Is(err, zones.ErrDeviceOnline):
		status, code, message = http.StatusConflict, "device_online", i18n.T("播放设备仍在线。", "The playback device is still online.")
	case errors.Is(err, zones.ErrVolumeFixed):
		status, code, message = http.StatusConflict, "volume_fixed", i18n.T("此设备不支持调整音量。", "This device does not support volume adjustment.")
	case errors.Is(err, zones.ErrRendererUnavailable):
		code, message = "renderer_unavailable", i18n.T("播放暂时不可用。", "Playback is temporarily unavailable.")
	}
	httpserver.WriteError(w, r, status, code, message)
}
