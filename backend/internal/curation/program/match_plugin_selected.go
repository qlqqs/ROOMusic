package program

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type selectedPluginAlbum struct {
	source curation.SourceSettings
	album  sources.Release
}

func (m *ModelMatcher) readSelectedPlugin(ctx context.Context, tx *sql.Tx, in ExternalMatchInput) (selectedPluginAlbum, error) {
	finder, source, err := m.sources.PluginAlbumFinder(ctx, in.Source, sources.AlbumTracks)
	if err != nil {
		return selectedPluginAlbum{}, err
	}
	var header sources.Release
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT body FROM external_snapshots WHERE source=$1 AND entity_type='album_candidate' AND entity_id=$2 AND request=$3`, source.ID, in.ExternalID, source.PluginHash).Scan(&raw)
	if err == nil {
		if err = json.Unmarshal(raw, &header); err != nil {
			return selectedPluginAlbum{}, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return selectedPluginAlbum{}, err
	}
	body, err := sources.ReadAlbum(ctx, finder, in.ExternalID, 4)
	if errors.Is(err, sources.ErrNotFound) {
		return selectedPluginAlbum{}, operations.NotFound("not_found", i18n.T("插件专辑不存在。", "Album not found in the plugin."))
	}
	if err != nil {
		return selectedPluginAlbum{}, err
	}
	header.ID, header.Media, header.TotalTracks, header.Complete = body.ID, body.Media, body.TotalTracks, body.Complete
	header.SourceURL = cmp.Or(body.SourceURL, header.SourceURL)
	if len(body.Artwork) > 0 {
		header.Artwork = body.Artwork
	}
	return selectedPluginAlbum{source, header}, nil
}

// 管家已选定专辑，只在两边各有一个相同碟号与曲序时建立曲目对应。
func (p selectedPluginAlbum) match(e catalog.CurationEvidence) MatchResult {
	r := pluginTrackIDs(p.album)
	m := MatchResult{Source: p.source.ID, Status: "matched", Rule: "user_selected", Level: "release", Release: &r}
	local := map[[2]int]string{}
	for _, t := range e.Tracks {
		k := [2]int{t.Disc, t.Position}
		if _, dup := local[k]; dup {
			local[k] = ""
		} else {
			local[k] = t.ID
		}
	}
	remote := map[[2]int]int{}
	for _, d := range r.Media {
		for _, t := range d.Tracks {
			remote[[2]int{d.Position, t.Position}]++
		}
	}
	for _, d := range r.Media {
		for _, t := range d.Tracks {
			k := [2]int{d.Position, t.Position}
			if id := local[k]; id != "" && remote[k] == 1 {
				m.Pairs = append(m.Pairs, TrackPair{TrackID: id, RecordingID: t.ID})
			}
		}
	}
	return m
}

func (m *ModelMatcher) pluginSelectionEvidence(ctx context.Context, tx *sql.Tx, id string) (catalog.CurationEvidence, error) {
	e, err := m.evidence(ctx, tx, id)
	if err != nil {
		return e, err
	}
	var eligible bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_eligible_releases WHERE id=$1)`, id).Scan(&eligible)
	if err == nil && !eligible {
		return e, operations.Conflict("not_eligible", i18n.T("此发行不符合整理条件。", "This release is ineligible for curation."))
	}
	return e, err
}

func (m *ModelMatcher) previewPlugin(ctx context.Context, tx *sql.Tx, in ExternalMatchInput) (ExternalMatchPreview, error) {
	var out ExternalMatchPreview
	e, err := m.pluginSelectionEvidence(ctx, tx, in.ReleaseID)
	if err != nil {
		return out, err
	}
	selected, err := m.readSelectedPlugin(ctx, tx, in)
	if err != nil {
		return out, err
	}
	match := selected.match(e)
	out = ExternalMatchPreview{Source: in.Source, Target: e.Title, Level: "release", ExternalID: in.ExternalID, Edition: pluginExternalSummary(e, match), Changes: []MatchChange{}}
	fields := pluginReleaseFields(e, match)
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		out.Changes = append(out.Changes, MatchChange{Field: field, After: fields[field].Value})
	}
	for _, r := range pluginTrackFields(e, match) {
		for _, field := range slices.Sorted(maps.Keys(r.Fields)) {
			out.Changes = append(out.Changes, MatchChange{Field: "track/" + r.TrackID + "/" + field, After: r.Fields[field].Value})
		}
	}
	return out, tx.Commit()
}

func (m *ModelMatcher) selectPlugin(ctx context.Context, tx *sql.Tx, writer *curation.Writer, in ExternalMatchInput, actor, key string, origin operations.Origin) (ExternalMatchResult, error) {
	var out ExternalMatchResult
	selected, err := m.readSelectedPlugin(ctx, tx, in)
	if err != nil {
		return out, err
	}
	if err = writer.LockEditionReview(ctx, tx, in.ReleaseID); err != nil {
		return out, err
	}
	current, err := m.sources.LockPluginVersion(ctx, tx, selected.source)
	if err != nil {
		return out, err
	}
	if !current {
		return out, staleItem()
	}
	e, err := m.pluginSelectionEvidence(ctx, tx, in.ReleaseID)
	if err != nil {
		return out, err
	}
	now := time.Now()
	ref, err := storePluginSnapshot(ctx, tx, in.Source, "release", in.ExternalID, "album_tracks", selected.album, now)
	if err != nil {
		return out, err
	}
	ref.FileDigest = e.FileDigest
	var previous []byte
	if err = tx.QueryRowContext(ctx, `SELECT (SELECT to_jsonb(m) FROM curation_release_match_results m WHERE release_id=$1 AND source=$2 AND status IN ('conflict','unmatched') FOR UPDATE)`, in.ReleaseID, in.Source).Scan(&previous); err != nil {
		return out, err
	}
	applied, err := applyPluginMatch(ctx, tx, writer, e, selected.source, selected.match(e), ref, ApplyOptions{Key: key, ConfirmedBy: actor, ConversationID: origin.ConversationID})
	if err != nil {
		return out, err
	}
	if err = curation.SaveReleaseMatchResult(ctx, tx, e.ID, curation.ReleaseMatchResult{Source: in.Source, Status: "matched", CheckedAt: &now, Reason: "user_selected", SnapshotID: ref.ID}); err != nil {
		return out, err
	}
	for _, kind := range []string{"release_match", "recording_match"} {
		if err = curation.ResolvePendingItems(ctx, tx, e.ID, kind, "user_selected"); err != nil {
			return out, err
		}
	}
	message := i18n.Stored(i18n.T("封面和歌词稍后自动补齐", "Cover art and lyrics will be filled in automatically."))
	out = ExternalMatchResult{ExternalMatchInput: in, MatchApplied: applied, Level: "release", Message: message.In(i18n.FromContext(ctx))}
	_, err = tx.ExecContext(ctx, `UPDATE operations SET response=response || $2::jsonb, before_state=CASE WHEN $3::jsonb IS NULL THEN before_state ELSE before_state || jsonb_build_object('previous_plugin_result',$3::jsonb,'file_digest',$4::text) END WHERE id=$1`, applied.OperationID, jsonValue(externalMatchReceipt{out, message}), previous, e.FileDigest)
	return out, err
}
