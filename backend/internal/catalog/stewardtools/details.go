package stewardtools

import (
	"context"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
)

func pageBounds(p input, length int) (int, int) {
	start := min((p.Page-1)*p.PageSize, length)
	return start, min(start+p.PageSize, length)
}

func detailReader(store *catalog.Store, read func(context.Context, catalog.Queryer, input) (any, error)) func(context.Context, input) (any, error) {
	return func(ctx context.Context, p input) (any, error) {
		return catalog.ReadSnapshot(ctx, store, func(q catalog.Queryer) (any, error) { return read(ctx, q, p) })
	}
}

func albumReader(ctx context.Context, q catalog.Queryer, p input) (any, error) {
	store := catalog.NewStore(q)
	result, err := store.LoadReleaseGroup(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	layers, err := store.ShownFieldLayers(ctx, result.Representative.ID, "")
	if err != nil {
		return nil, err
	}
	total := len(result.Releases)
	start, end := pageBounds(p, total)
	result.Releases = result.Releases[start:end]
	return struct {
		catalog.ReleaseGroupDetail
		FieldLayers       map[string]catalog.ShownField `json:"field_layers"`
		Pagination        map[string]any                `json:"pagination"`
		ReleasesTruncated bool                          `json:"releases_truncated"`
	}{result, layers, pagination(p, int64(total)), result.ReleaseCount > int64(total)}, nil
}

func releaseReader(ctx context.Context, q catalog.Queryer, p input) (any, error) {
	store := catalog.NewStore(q)
	detail, err := store.LoadReleaseDetail(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	media, total := pageMedia(detail.Media, p)
	detail.Media = media
	tracks := map[string]bool{"": true}
	for _, medium := range media {
		for _, track := range medium.Tracks {
			tracks[track.ID] = true
		}
	}
	detail.Provenance = slices.DeleteFunc(detail.Provenance, func(field catalog.FieldProvenance) bool { return field.Field == "lyrics" || !tracks[field.TrackID] })
	return struct {
		catalog.ReleaseDetail
		Pagination map[string]any `json:"pagination"`
	}{detail, pagination(p, int64(total))}, nil
}

func pageMedia(media []catalog.ReleaseMedium, p input) ([]catalog.ReleaseMedium, int) {
	total := 0
	for _, medium := range media {
		total += len(medium.Tracks)
	}
	start, end := pageBounds(p, total)
	result := make([]catalog.ReleaseMedium, 0, len(media))
	offset := 0
	for _, medium := range media {
		next := offset + len(medium.Tracks)
		if start < next && end > offset {
			medium.Tracks = medium.Tracks[max(0, start-offset):min(len(medium.Tracks), end-offset)]
			result = append(result, medium)
		}
		offset = next
	}
	return result, total
}

func trackReader(ctx context.Context, q catalog.Queryer, p input) (any, error) {
	store := catalog.NewStore(q)
	summaries, err := store.LoadTrackSummaries(ctx, []string{p.ID})
	if err != nil {
		return nil, err
	}
	summary, exists := summaries[p.ID]
	if !exists {
		return nil, catalog.ErrTrackNotFound
	}
	var detail *catalog.ReleaseTrack
	var revision int64
	if summary.Present {
		state, err := governance.NewStore(q).LoadTrackCorrectionState(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		revision = state.Revision
		media, err := store.LoadReleaseMedia(ctx, summary.Release.ID)
		if err != nil {
			return nil, err
		}
		for _, medium := range media {
			for _, track := range medium.Tracks {
				if track.ID == p.ID {
					detail = &track
				}
			}
		}
	}
	layers, err := store.ShownFieldLayers(ctx, summary.Release.ID, p.ID)
	if err != nil {
		return nil, err
	}
	// ReleaseTrack 的 Source 已由读取层投影为文件名；两种 DTO 都没有歌词字段。
	return struct {
		catalog.TrackSummary
		FieldLayers map[string]catalog.ShownField `json:"field_layers"`
		Revision    int64                         `json:"revision,omitempty"`
		Detail      *catalog.ReleaseTrack         `json:"detail"`
	}{summary, layers, revision, detail}, nil
}

func evidenceReader(store *catalog.Store) func(context.Context, input) (any, error) {
	return func(ctx context.Context, p input) (any, error) {
		exists, err := store.ReleaseExists(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, catalog.ErrReleaseNotFound
		}
		fields, err := store.LoadProvenance(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		safe := slices.DeleteFunc(fields, func(field catalog.FieldProvenance) bool { return field.Field == "lyrics" })
		return map[string]any{"release_id": p.ID, "fields": safe}, nil
	}
}
