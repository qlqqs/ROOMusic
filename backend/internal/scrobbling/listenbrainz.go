package scrobbling

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
)

const listenBatchSize = 1000
const maxListenBytes = 10240
const maxSubmitBytes = 10240000

func (s *Service) brainzEndpoint(base, role string) (string, string) {
	if s.mock != "" && base == listenBrainzOfficial {
		return s.mock + "/listenbrainz", "admin"
	}
	return base, role
}

func (s *Service) validate(ctx context.Context, tx *sql.Tx, role, base, token string) (string, error) {
	base, role = s.brainzEndpoint(base, role)
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/1/validate-token", nil)
	if err != nil {
		return "", ErrInvalid
	}
	req.Header.Set("Authorization", "Token "+token)
	var response struct {
		Valid *bool  `json:"valid"`
		Name  string `json:"user_name"`
	}
	if err := s.request(ctx, tx, role, req, &response, false); err != nil {
		return "", err
	}
	if response.Valid == nil {
		return "", ErrUnavailable
	}
	if !*response.Valid {
		return "", ErrCredential
	}
	if response.Name == "" || response.Name == token {
		return "", ErrUnavailable
	}
	return response.Name, nil
}

type additionalInfo struct {
	Recording   string `json:"recording_mbid,omitempty"`
	Release     string `json:"release_mbid,omitempty"`
	Duration    int    `json:"duration_ms,omitempty"`
	Position    int    `json:"tracknumber,omitempty"`
	Client      string `json:"submission_client"`
	Version     string `json:"submission_client_version"`
	AlbumArtist string `json:"release_artist_name,omitempty"`
}
type metadata struct {
	Artist string         `json:"artist_name"`
	Title  string         `json:"track_name"`
	Album  string         `json:"release_name,omitempty"`
	Info   additionalInfo `json:"additional_info"`
}
type listen struct {
	At    *int64   `json:"listened_at,omitempty"`
	Track metadata `json:"track_metadata"`
}
type submission struct {
	Type    string            `json:"listen_type"`
	Payload []json.RawMessage `json:"payload"`
}

func (s *Service) submitBrainz(ctx context.Context, tx *sql.Tx, role, base, token string, tracks []track, playing bool) (batchResult, error) {
	version := buildinfo.Current().Version
	if version == "" {
		version = "dev"
	}
	payload := submission{Type: "import"}
	// 空数组和空切片编码长度不同；预算预留最长的 listen_type 和方括号。
	size := len(`{"listen_type":"playing_now","payload":[]}`)
	var out batchResult
	var submitted []string
	for _, t := range tracks {
		item := listen{Track: metadata{t.artist, t.title, t.album, additionalInfo{t.recordingMBID, t.releaseMBID, t.durationMS, t.position, "ROOMusic", version, t.albumArtist}}}
		if !playing {
			sec := t.start.Unix()
			item.At = &sec
		}
		raw, err := json.Marshal(item)
		if err != nil {
			return out, err
		}
		if len(raw) > maxListenBytes {
			out.done = append(out.done, t.playID)
			continue
		}
		if size+len(raw)+1 > maxSubmitBytes {
			break
		}
		payload.Payload = append(payload.Payload, raw)
		submitted = append(submitted, t.playID)
		size += len(raw) + 1
	}
	if len(submitted) == 0 {
		return out, nil
	}
	if playing {
		payload.Type = "playing_now"
	} else if len(submitted) == 1 && !tracks[0].history {
		payload.Type = "single"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return out, err
	}
	base, role = s.brainzEndpoint(base, role)
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/1/submit-listens", bytes.NewReader(body))
	if err != nil {
		return out, ErrInvalid
	}
	req.Header.Set("Authorization", "Token "+token)
	req.Header.Set("Content-Type", "application/json")
	var res struct {
		Status string `json:"status"`
	}
	err = s.request(ctx, tx, role, req, &res, false)
	if !playing && errors.Is(err, errListenRejected) {
		if len(submitted) == 1 {
			out.done = append(out.done, submitted[0])
		} else {
			out.nextLimit = len(submitted) / 2
		}
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if res.Status != "ok" {
		return out, ErrUnavailable
	}
	out.done = append(out.done, submitted...)
	out.delivered = submitted
	out.sent = true
	return out, nil
}
