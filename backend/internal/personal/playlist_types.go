package personal

import (
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type PlaylistState struct {
	SystemKind     *string   `json:"system_kind"`
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Revision       int64     `json:"revision"`
	TrackCount     int64     `json:"track_count"`
	TrackLimit     int       `json:"track_limit"`
	OverLimitCount int64     `json:"over_limit_count"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (p *PlaylistState) LocalizeName(locale i18n.Locale) {
	if p.SystemKind != nil && *p.SystemKind == "daily_mix" {
		p.Name = i18n.T("每日推荐", "Daily Mix").In(locale)
	}
}

type ItemRef struct {
	ID       string    `json:"id"`
	TrackID  string    `json:"track_id"`
	Position int64     `json:"position"`
	AddedAt  time.Time `json:"added_at"`
}
type playlistItem struct {
	ItemRef
	OrderKey int64
}

const playlistColumns = `id::text,name,revision,track_count,created_at,updated_at,system_kind`

type scanner interface{ Scan(...any) error }

func scanPlaylist(row scanner) (PlaylistState, error) {
	var p PlaylistState
	err := row.Scan(&p.ID, &p.Name, &p.Revision, &p.TrackCount, &p.CreatedAt, &p.UpdatedAt, &p.SystemKind)
	p.TrackLimit = TrackLimit
	p.OverLimitCount = max(p.TrackCount-TrackLimit, 0)
	p.CreatedAt = p.CreatedAt.UTC()
	p.UpdatedAt = p.UpdatedAt.UTC()
	return p, err
}
