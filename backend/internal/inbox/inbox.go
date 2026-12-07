// Package inbox 汇总管理员待处理和已处理的对象。
package inbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
)

var categories = map[string][]string{
	"open": apicontract.InboxOpenCategories(), "done": apicontract.InboxDoneCategories(),
}

func ValidFilter(view, category string) bool {
	values, ok := categories[view]
	return ok && (category == "" || slices.Contains(values, category))
}

type ReleaseItem struct {
	Release catalog.ReleaseSummary `json:"release"`
	GroupID string                 `json:"group_id"`
	Edition *string                `json:"edition"`
}
type Item struct {
	Key  string    `json:"key"`
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
	*ReleaseItem
	Report json.RawMessage        `json:"report,omitempty"`
	Claim  *governance.ClaimEntry `json:"claim,omitempty"`
	Artist any                    `json:"artist,omitempty"`
	Open   json.RawMessage        `json:"open"`
	Done   json.RawMessage        `json:"done"`
}
type pagination struct {
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Total    int `json:"total"`
}
type Page struct {
	Items      []Item                    `json:"items"`
	Summary    map[string]map[string]int `json:"summary"`
	Pagination pagination                `json:"pagination"`
}
type indexRow struct {
	Item
	ArtistKind string `json:"artist_kind"`
	Position   int    `json:"pos"`
}

func List(ctx context.Context, db *sql.DB, rule int16, view, category string, page, size int) (Page, error) {
	return catalog.ReadWithLocalJITOff(ctx, db, func(tx *sql.Tx) (Page, error) {
		return list(ctx, tx, rule, view, category, page, size)
	})
}

func list(ctx context.Context, tx *sql.Tx, rule int16, view, category string, page, size int) (Page, error) {
	out := Page{Items: []Item{}, Summary: map[string]map[string]int{}, Pagination: pagination{Page: page, PageSize: size}}
	var items, counts []byte
	if err := tx.QueryRowContext(ctx, indexSQL, rule, view, category, size, (page-1)*size).Scan(&items, &counts); err != nil {
		return out, err
	}
	var rows []indexRow
	if err := json.Unmarshal(items, &rows); err != nil {
		return out, err
	}
	if err := json.Unmarshal(counts, &out.Summary); err != nil {
		return out, err
	}
	for view, names := range categories {
		if out.Summary[view] == nil {
			out.Summary[view] = map[string]int{}
		}
		for _, k := range append(slices.Clone(names), "all") {
			if _, ok := out.Summary[view][k]; !ok {
				out.Summary[view][k] = 0
			}
		}
	}
	filter := category
	if filter == "" {
		filter = "all"
	}
	out.Pagination.Total = out.Summary[view][filter]
	if err := loadItems(ctx, tx, view, rows, &out); err != nil {
		return out, err
	}
	return out, nil
}

func loadItems(ctx context.Context, tx *sql.Tx, view string, rows []indexRow, out *Page) error {
	var releases, claims []string
	positions := map[string][]int{}
	for _, row := range rows {
		switch row.Kind {
		case "release":
			releases = append(releases, strings.TrimPrefix(row.Key, "release:"))
		case "artist":
			positions[row.ArtistKind] = append(positions[row.ArtistKind], row.Position)
		case "claim":
			claims = append(claims, strings.TrimPrefix(row.Key, "claim:"))
		}
	}
	summaries, err := catalog.NewStore(tx).LoadMetadataReleaseSummaries(ctx, releases)
	if err != nil {
		return err
	}
	entries := map[string]*governance.ClaimEntry{}
	if len(claims) > 0 {
		page, err := governance.NewStore(tx).InboxClaims(ctx, claims)
		if err != nil {
			return err
		}
		for i := range page.Items {
			entry := &page.Items[i]
			entries[entry.Release.ID] = entry
		}
	}
	artists := map[string]map[int]any{}
	for kind, list := range positions {
		artists[kind], err = governance.ReadInboxArtists(ctx, tx, kind, view == "done", list)
		if err != nil {
			return err
		}
	}
	for _, row := range rows {
		switch row.Kind {
		case "release":
			summary, ok := summaries[strings.TrimPrefix(row.Key, "release:")]
			if !ok {
				return errors.New("missing inbox release")
			}
			row.ReleaseItem = &ReleaseItem{summary.ReleaseSummary, summary.GroupID, summary.Edition}
		case "claim":
			row.Claim = entries[strings.TrimPrefix(row.Key, "claim:")]
		case "report":
			row.Report, row.Open = row.Open, nil
		case "artist":
			row.Artist = artists[row.ArtistKind][row.Position]
		}
		out.Items = append(out.Items, row.Item)
	}
	return nil
}
