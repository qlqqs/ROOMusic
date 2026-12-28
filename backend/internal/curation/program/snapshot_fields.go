package program

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

// MusicBrainzTrackIDs 把核对产生的录音对应还原到发行曲目。同一录音可在一张发行中出现多次。
// 全碟核对的对应按已核实的曲序排列；标签命中的子集按已核实的碟号、曲位取曲目。
func MusicBrainzTrackIDs(e catalog.CurationEvidence, m MatchResult) map[string]string {
	if m.Rule == "selected" {
		return m.SelectedTrackIDs
	}
	ids := make(map[string]string, len(m.Pairs))
	if m.Release == nil || len(m.Pairs) == 0 {
		return ids
	}
	type position struct{ disc, track int }
	byPosition := map[position]sources.Track{}
	byRecording := map[string][]sources.Track{}
	var ordered []sources.Track
	media, _ := orderedMatchMedia(*m.Release, len(e.DiscPositions()))
	for _, disc := range media {
		tracks := slices.Clone(disc.Tracks)
		slices.SortStableFunc(tracks, func(a, b sources.Track) int { return cmp.Compare(a.Position, b.Position) })
		for _, track := range tracks {
			byRecording[track.RecordingID] = append(byRecording[track.RecordingID], track)
			ordered = append(ordered, track)
			byPosition[position{disc.Position, track.Position}] = track
		}
	}
	positions := make(map[string]position, len(e.Tracks))
	for _, t := range e.Tracks {
		positions[t.ID] = position{t.Disc, t.Position}
	}
	for i, pair := range m.Pairs {
		t := byPosition[positions[pair.TrackID]]
		if variants := byRecording[pair.RecordingID]; len(variants) == 1 {
			t = variants[0]
		} else if len(m.Pairs) == len(ordered) {
			t = ordered[i]
		}
		if pair.RecordingID != "" && t.ID != "" && t.RecordingID == pair.RecordingID {
			ids[t.ID] = pair.TrackID
		}
	}
	return ids
}

// 旧候选和只提供解析实体的来源没有原文，沿用基本、版本和曲目字段的写入规则。
func (p *matchWritePlan) planSnapshot(ctx context.Context, db operations.Queryer, m MatchResult) error {
	var raw []byte
	err := db.QueryRowContext(ctx, `SELECT id,body,fetched_at FROM external_snapshots WHERE source='musicbrainz' AND entity_type='release' AND entity_id=$1 ORDER BY fetched_at DESC,request LIMIT 1`, m.Release.ID).Scan(&p.snapshotID, &raw, &p.snapshotFetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		p.fields = externalReleaseFields(p.evidence, *m.Release)
		if p.fields["album_artist"].Mode != "" {
			p.albumCredit = &curation.ReleaseArtistCredit{ReleaseID: m.Release.ID, Artists: m.Release.Artists}
		}
		if m.canFillTrackFields() {
			p.tracks = planTrackFields(p.evidence, m)
			p.trackTitleSource = m.RepresentativeID
		}
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := musicbrainz.ReleaseFieldValues(raw, MusicBrainzTrackIDs(p.evidence, m), catalog.NormalizeAlbumTypes, metadata.MissingLabelValue)
	if err != nil {
		return err
	}
	p.fields = map[string]catalog.CorrectionIntent{}
	tracks := map[string]map[string]catalog.CorrectionIntent{}
	discNumbers := map[string]int{}
	if media, dropped := orderedMatchMedia(*m.Release, len(p.evidence.DiscPositions())); dropped {
		for i, disc := range media {
			discNumbers[strconv.Itoa(disc.Position)] = i + 1
		}
	}
	for _, row := range rows {
		fields := p.fields
		if row.TrackID != "" {
			fields = tracks[row.TrackID]
			if fields == nil {
				fields = map[string]catalog.CorrectionIntent{}
				tracks[row.TrackID] = fields
			}
		}
		var value any
		if err := json.Unmarshal(row.Value, &value); err != nil {
			return err
		}
		if row.Field == "disc_number" {
			if n, ok := discNumbers[string(row.Value)]; ok {
				value = n
			}
		}
		fields[row.Field] = catalog.CorrectionIntent{Mode: catalog.CorrectionSet, Value: value}
	}
	p.albumCredit = &curation.ReleaseArtistCredit{ReleaseID: m.Release.ID, Artists: m.Release.Artists}
	credits := releaseTrackCredits(m.Release)
	for _, pair := range m.Pairs {
		if fields := tracks[pair.TrackID]; len(fields) > 0 {
			p.tracks = append(p.tracks, curation.TrackRequest{TrackID: pair.TrackID, ReleaseID: p.evidence.ID, Fields: fields, ArtistCredit: credits[pair.RecordingID], RecordingID: pair.RecordingID})
		}
	}
	return nil
}

func writeSnapshotFields(ctx context.Context, w *curation.Writer, p matchWritePlan, request curation.LinkRequest, write matchStep, record func(string)) error {
	source := curation.Source{Kind: "source", Provider: "musicbrainz", WriterLevel: catalog.LevelProgramExternal, BasisText: request.Source.BasisText, Basis: request.Source.Basis,
		MatchOperationID: request.Source.MatchOperationID, Snapshot: &curation.ReleaseFieldSnapshot{ID: p.snapshotID, FetchedAt: p.snapshotFetchedAt, FileDigest: p.evidence.FileDigest}}
	if len(p.fields) > 0 {
		if err := write(ctx, "release_snapshot_fields", func(batch, key string) error {
			r, err := w.Apply(ctx, curation.Request{ReleaseID: p.evidence.ID, Fields: p.fields, Source: source, BatchID: batch, Key: key,
				ConversationID: request.ConversationID, ConfirmedBy: request.ConfirmedBy, ArtistCredit: p.albumCredit})
			record(r.OperationID)
			return err
		}); err != nil {
			return err
		}
	}
	request.Source = source
	return writeTrackFields(ctx, w, p.tracks, request, write, record)
}

func releaseMatchOwner(ctx context.Context, db operations.Queryer, id, external string) (string, error) {
	var owner string
	err := db.QueryRowContext(ctx, `SELECT coalesce(operation_id::text,'') FROM external_links WHERE object_type='release' AND source='musicbrainz' AND object_id=$1 AND external_id=$2`, id, external).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errReleaseChanged
	}
	return owner, err
}
