package recommend

import (
	"cmp"
	"context"
	"database/sql"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/listening"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

type TrackFilter struct {
	Tags      []similar.TagCondition `json:"tags"`
	Listening ListeningFilter        `json:"listening"`
	Exclude   []string               `json:"exclude_track_ids"`
}
type ListeningFilter struct {
	MinPlays  *int  `json:"play_count_min"`
	MaxPlays  *int  `json:"play_count_max"`
	Within    *int  `json:"played_within_days"`
	NotWithin *int  `json:"not_played_within_days"`
	Favorite  *bool `json:"favorite"`
	MinRating *int  `json:"rating_min"`
	MaxRating *int  `json:"rating_max"`
}
type TrackResult struct {
	ID       string    `json:"track_id"`
	Title    string    `json:"title"`
	Artist   string    `json:"artist"`
	Album    string    `json:"album"`
	Year     *int      `json:"year"`
	Duration *float64  `json:"duration_seconds"`
	Scores   []float64 `json:"scores,omitempty"`
}
type TrackPage struct {
	Tracks  []TrackResult `json:"tracks"`
	Matched int           `json:"matched_count"`
}

type CandidateIDs func(context.Context, *sql.Tx) ([]string, error)

func (s *Service) SoundAvailable() bool { return s.sonic.Available() }

type TagCount struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

func (s *Service) SoundTags(ctx context.Context, threshold float64) (map[string][]TagCount, error) {
	counts, err := s.sonic.TagCounts(ctx, threshold)
	if err != nil {
		return nil, err
	}
	groups := map[string][]TagCount{"genre": {}, "mood": {}, "theme": {}, "instrument": {}}
	for key, count := range counts {
		if count == 0 {
			continue
		}
		group, _, prefixed := strings.Cut(key, ":")
		if !prefixed {
			group = "mood"
		}
		groups[group] = append(groups[group], TagCount{key, count})
	}
	for group, items := range groups {
		slices.SortFunc(items, func(a, b TagCount) int { return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Key, b.Key)) })
		if group == "genre" {
			groups[group] = items[:min(80, len(items))]
		}
	}
	return groups, nil
}

func (s *Service) tagScores(ctx context.Context, tags []similar.TagCondition) (map[string][]float64, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	if !s.SoundAvailable() {
		return nil, similar.ErrUnavailable
	}
	matches, err := s.sonic.TagMatches(ctx, tags)
	if err != nil {
		return nil, err
	}
	scores := make(map[string][]float64, len(matches))
	for _, m := range matches {
		scores[m.TrackID] = m.Scores
	}
	return scores, nil
}

type playStats struct {
	plays int
	last  time.Time
}

func (s *Service) filtered(ctx context.Context, tx *sql.Tx, user string, read CandidateIDs, f TrackFilter, order string, scores map[string][]float64) ([]string, error) {
	ids, err := read(ctx, tx)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	l := f.Listening
	var history map[string]playStats
	if l.MinPlays != nil || l.MaxPlays != nil || l.Within != nil || l.NotWithin != nil || order == "most_played" || order == "least_recently_played" {
		rows, err := listening.RecommendationWeights(ctx, tx, user, now)
		if err != nil {
			return nil, err
		}
		history = make(map[string]playStats, len(rows))
		for _, row := range rows {
			p := playStats{plays: row.Plays}
			if row.LastPlayed != nil {
				p.last = *row.LastPlayed
			}
			history[row.TrackID] = p
		}
	}
	var prefs map[string]personal.TrackPreference
	if l.Favorite != nil || l.MinRating != nil || l.MaxRating != nil {
		rows, err := personal.TrackPreferences(ctx, tx, user)
		if err != nil {
			return nil, err
		}
		prefs = make(map[string]personal.TrackPreference, len(rows))
		for _, p := range rows {
			prefs[p.TrackID] = p
		}
	}
	excluded := make(map[string]bool, len(f.Exclude))
	for _, id := range f.Exclude {
		excluded[id] = true
	}
	ids = slices.DeleteFunc(ids, func(id string) bool {
		if excluded[id] || scores != nil && scores[id] == nil {
			return true
		}
		p, h := prefs[id], history[id]
		if l.Favorite != nil && p.Favorite != *l.Favorite {
			return true
		}
		if (l.MinRating != nil || l.MaxRating != nil) && p.Rating == 0 {
			return true
		}
		if outside(p.Rating, l.MinRating, l.MaxRating) || outside(h.plays, l.MinPlays, l.MaxPlays) {
			return true
		}
		if l.Within != nil && h.last.Before(now.Add(-time.Duration(*l.Within)*24*time.Hour)) {
			return true
		}
		return l.NotWithin != nil && !h.last.Before(now.Add(-time.Duration(*l.NotWithin)*24*time.Hour))
	})
	if order == "random" {
		rand.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	} else if order != "" {
		slices.SortFunc(ids, func(a, b string) int {
			var by int
			switch order {
			case "tag_score":
				by = cmp.Compare(scores[b][0], scores[a][0])
			case "most_played":
				by = cmp.Compare(history[b].plays, history[a].plays)
			case "least_recently_played":
				by = history[a].last.Compare(history[b].last)
			}
			return cmp.Or(by, strings.Compare(a, b))
		})
	}
	return ids, nil
}
func outside(v int, low, high *int) bool { return low != nil && v < *low || high != nil && v > *high }

func (s *Service) FindTracks(ctx context.Context, user string, read CandidateIDs, f TrackFilter, order string, limit int) (TrackPage, error) {
	scores, err := s.tagScores(ctx, f.Tags)
	if err != nil {
		return TrackPage{}, err
	}
	return catalog.ReadWithLocalJITOff(ctx, s.db, func(tx *sql.Tx) (TrackPage, error) {
		ids, err := s.filtered(ctx, tx, user, read, f, order, scores)
		if err != nil {
			return TrackPage{}, err
		}
		return trackPage(ctx, catalog.NewStore(tx), ids[:min(limit, len(ids))], scores, len(ids))
	})
}

func (s *Service) SimilarTracks(ctx context.Context, user string, read CandidateIDs, f TrackFilter, seeds []similar.Seed, count int) (TrackPage, error) {
	scores, err := s.tagScores(ctx, f.Tags)
	if err != nil {
		return TrackPage{}, err
	}
	var allow map[string]bool
	if read != nil {
		ids, err := catalog.ReadWithLocalJITOff(ctx, s.db, func(tx *sql.Tx) ([]string, error) { return s.filtered(ctx, tx, user, read, f, "", scores) })
		if err != nil {
			return TrackPage{}, err
		}
		allow = make(map[string]bool, len(ids))
		for _, id := range ids {
			allow[id] = true
		}
	}
	ids, matched, err := s.sonic.SeededTracks(ctx, seeds, allow, f.Exclude, count)
	if err != nil {
		return TrackPage{}, err
	}
	return catalog.ReadWithLocalJITOff(ctx, s.db, func(tx *sql.Tx) (TrackPage, error) { return trackPage(ctx, catalog.NewStore(tx), ids, scores, matched) })
}

func trackPage(ctx context.Context, store *catalog.Store, ids []string, scores map[string][]float64, matched int) (TrackPage, error) {
	summaries, err := store.LoadTrackSummaries(ctx, ids)
	if err != nil {
		return TrackPage{}, err
	}
	out := TrackPage{Tracks: make([]TrackResult, 0, len(ids)), Matched: matched}
	for _, id := range ids {
		t, ok := summaries[id]
		if !ok || !t.Present {
			continue
		}
		out.Tracks = append(out.Tracks, TrackResult{ID: id, Title: t.Title, Artist: t.Artist, Album: t.Release.AlbumTitle, Year: t.Release.Year, Duration: t.DurationSeconds, Scores: scores[id]})
	}
	return out, nil
}
