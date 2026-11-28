package curation

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

type releaseArtworkReader interface {
	ReleaseArtworks(context.Context, []string) (map[string]*catalog.ReleaseArtwork, error)
}

// 仅解开当前页的发行编号，候选、证据与分页统计沿用各列表的 JSON 投影。
func (w *Writer) pageWithArtworks(ctx context.Context, row *sql.Row) (json.RawMessage, error) {
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		return nil, err
	}
	var page struct {
		Items      []map[string]json.RawMessage `json:"items"`
		Pagination json.RawMessage              `json:"pagination"`
		Summary    json.RawMessage              `json:"summary,omitempty"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, err
	}
	if len(page.Items) == 0 {
		return raw, nil
	}
	ids := make([]string, len(page.Items))
	for i, item := range page.Items {
		if err := json.Unmarshal(item["release_id"], &ids[i]); err != nil {
			return nil, err
		}
	}
	artworks, err := w.releaseArtworks.ReleaseArtworks(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i, item := range page.Items {
		item["artwork"], err = json.Marshal(artworks[ids[i]])
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(page)
}
