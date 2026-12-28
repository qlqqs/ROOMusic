package recommend

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/listening"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

// candidates 只为有播放、收藏、评分或近期推荐记录的曲目建项。索引内的其余曲目都是未听过、无口味权重、
// 未推荐过的少听候选，由 generate 直接按索引下标处理。
func candidates(ctx context.Context, tx *sql.Tx, idx *similar.Index, user, date string, now time.Time) ([]*candidate, error) {
	tracks := map[string]*candidate{}
	get := func(id string) *candidate {
		t := tracks[id]
		if t == nil {
			t = &candidate{TrackIdentity: similar.TrackIdentity{ID: id}, daysSincePlay: 90}
			if at, ok := idx.Find(id); ok {
				t.TrackIdentity, t.at, t.indexed = idx.Identity(at), at, true
			}
			tracks[id] = t
		}
		return t
	}
	history, err := listening.RecommendationWeights(ctx, tx, user, now)
	if err != nil {
		return nil, err
	}
	for _, w := range history {
		t := get(w.TrackID)
		t.weight = w.Weight
		t.plays = w.Plays
		t.blocked = w.Paused
		if w.LastPlayed != nil {
			t.daysSincePlay = now.Sub(*w.LastPlayed).Hours() / 24
		}
	}
	prefs, err := personal.TrackPreferences(ctx, tx, user)
	if err != nil {
		return nil, err
	}
	for _, p := range prefs {
		t := get(p.TrackID)
		if p.Favorite {
			t.weight += 2
		}
		switch p.Rating {
		case 1, 2:
			t.blocked = true
		case 4:
			t.weight++
		case 5:
			t.weight += 2
		}
	}
	var pending []string
	for id, t := range tracks {
		if !t.indexed && !t.blocked && t.weight > 0 {
			pending = append(pending, id)
		}
	}
	if err := loadFamiliar(ctx, tx, tracks, pending); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT track_id,max(mix_date)::text
 FROM daily_mixes CROSS JOIN LATERAL unnest(track_ids) track_id
 WHERE user_id=$1 AND mix_date BETWEEN $2::date-7 AND $2::date GROUP BY track_id`, user, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, last string
		if err := rows.Scan(&id, &last); err != nil {
			return nil, err
		}
		get(id).lastMix = last
	}
	// 没有身份的是未分析且不作熟悉候选的曲目。
	out := slices.Collect(maps.Values(tracks))
	return slices.DeleteFunc(out, func(t *candidate) bool { return t.Album == "" }), rows.Err()
}

// 熟悉部分也可来自尚未完成分析的曲目，只补取带正权重的候选。
func loadFamiliar(ctx context.Context, tx *sql.Tx, tracks map[string]*candidate, pending []string) error {
	store := catalog.NewStore(tx)
	for batch := range slices.Chunk(pending, 1000) {
		active, err := activeTracks(ctx, tx, batch)
		if err != nil {
			return err
		}
		summaries, err := store.LoadTrackSummaries(ctx, active)
		if err != nil {
			return err
		}
		groups := make([]string, 0, len(summaries))
		for _, t := range summaries {
			groups = append(groups, t.GroupID)
		}
		reps, err := store.LoadReleaseGroupSummaries(ctx, groups)
		if err != nil {
			return err
		}
		for _, t := range summaries {
			rep := reps[t.GroupID].Representative
			if rep == nil || rep.ID != t.Release.ID {
				continue
			}
			artist := "name:" + strings.ToLower(t.Artist)
			if len(t.ArtistRefs) > 0 {
				artist = t.ArtistRefs[0].ArtistID
			}
			tracks[t.TrackID].TrackIdentity = similar.TrackIdentity{ID: t.TrackID, Album: t.GroupID, Artist: artist, Title: similar.TitleKey(t.Title)}
		}
	}
	return nil
}

// activeTracks 返回其中在场且根目录启用的曲目。
func activeTracks(ctx context.Context, tx *sql.Tx, ids []string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.id FROM tracks t JOIN library_roots r ON r.id=t.source_root_id
 WHERE t.id=ANY($1::text[]::uuid[]) AND t.source_status='present' AND r.status='active'`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var active []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		active = append(active, id)
	}
	return active, rows.Err()
}
