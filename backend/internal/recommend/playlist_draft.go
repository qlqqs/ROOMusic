package recommend

import (
	"context"
	"strings"
)

type PlaylistDraft struct {
	ID       string   `json:"draft_id"`
	Title    string   `json:"title"`
	Note     string   `json:"note"`
	IDs      []string `json:"track_ids"`
	Count    int      `json:"track_count"`
	Duration float64  `json:"duration_seconds"`
}
type UnavailableTracks []string

func (ids UnavailableTracks) Error() string {
	return "曲目不存在或不可播放：" + strings.Join(ids, "、")
}

// DraftPlaylist 每次按输入顺序重算完整草稿；读取失败或发现不可播放的曲目时整次拒绝。
func DraftPlaylist(ctx context.Context, id, title, note string, ids []string, durations func(context.Context, []string) (map[string]float64, error)) (PlaylistDraft, error) {
	draft := PlaylistDraft{ID: id, Title: title, Note: note}
	seen := make(map[string]bool, len(ids))
	for _, track := range ids {
		if !seen[track] {
			draft.IDs = append(draft.IDs, track)
			seen[track] = true
		}
	}
	times, err := durations(ctx, draft.IDs)
	if err != nil {
		return PlaylistDraft{}, err
	}
	var missing UnavailableTracks
	for _, track := range draft.IDs {
		seconds, ok := times[track]
		if !ok {
			missing = append(missing, track)
			continue
		}
		draft.Duration += seconds
	}
	if len(missing) > 0 {
		return PlaylistDraft{}, missing
	}
	draft.Count = len(draft.IDs)
	return draft, nil
}
