package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func pluginLinks(id string, m MatchResult) []curation.LinkIntent {
	var links []curation.LinkIntent
	if m.Release != nil {
		links = append(links, curation.LinkIntent{ObjectType: "release", ObjectID: id, ExternalID: m.Release.ID})
	}
	for _, p := range m.Pairs {
		links = append(links, curation.LinkIntent{ObjectType: "track", ObjectID: p.TrackID, ExternalID: p.RecordingID})
	}
	return links
}

func pluginReleaseFields(e catalog.CurationEvidence, m MatchResult) map[string]catalog.CorrectionIntent {
	r := m.Release
	fields := externalReleaseFields(e, *r)
	var types []string
	_ = json.Unmarshal(e.FieldInputs["album_type"], &types)
	gaps := map[string]bool{"title": e.TitlePlaceholder, "album_artist": e.AlbumArtist == "" || e.ArtistPlaceholder,
		"year": e.Year == 0, "label": e.Label == "", "catalog_number": e.CatalogNumber == "", "barcode": len(e.Barcodes) == 0 && e.Barcode == "",
		"genre": len(e.Genres) == 0, "album_type": len(types) == 0}
	if genres := metadata.SplitGenres(r.Genres...); len(genres) > 0 {
		fields["genre"] = catalog.CorrectionIntent{Mode: catalog.CorrectionSet, Value: genres}
	}
	// 年份、流派和专辑艺人与版本无关。
	editionIndependent := map[string]bool{"year": true, "genre": true, "album_artist": true}
	for name := range fields {
		if !gaps[name] || e.Corrected[name] || e.Automatic[name] || m.MultipleEditions && !editionIndependent[name] {
			delete(fields, name)
		}
	}
	return fields
}

func storePluginSnapshot(ctx context.Context, tx *sql.Tx, source, kind, id, request string, body any, at time.Time) (curation.ReleaseFieldSnapshot, error) {
	var ref curation.ReleaseFieldSnapshot
	err := tx.QueryRowContext(ctx, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at) VALUES ($1,$2,$3,$4,$5,$6)
 ON CONFLICT(source,entity_type,entity_id,request) DO UPDATE SET body=excluded.body,fetched_at=excluded.fetched_at RETURNING id,fetched_at`, source, kind, id, request, jsonValue(body), at).Scan(&ref.ID, &ref.FetchedAt)
	return ref, err
}

func retainedPluginAlbum(e catalog.CurationEvidence, source string, m MatchResult) string {
	if m.Status == "matched" && m.Release != nil {
		for _, linked := range e.PluginAlbums {
			if linked.Source == source && linked.AlbumID != m.Release.ID {
				return linked.AlbumID
			}
		}
	}
	return ""
}

func (a *pluginAttempt) finishMatch(ctx context.Context, tx *sql.Tx) error {
	a.cursor.Status = "matched"
	a.cursor.Cache = nil
	a.run.Retry = nil
	if a.run.RequerySources != nil {
		// 同一行可能还登记了其他来源，已完成的来源与其对应一同提交。
		_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET result=$2,updated_at=now()
 WHERE subject='plugin_release' AND target_id=$1`, a.state.TargetID, jsonValue(a.run))
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='matched',needs_work=false,manual_requested_at=NULL,redo_requested_at=NULL,next_attempt_at=NULL,result=$2,updated_at=now() WHERE subject='plugin_release' AND target_id=$1`, a.state.TargetID, jsonValue(a.run))
	return err
}

func (w *Worker) savePluginDecision(ctx context.Context, e catalog.CurationEvidence, a *pluginAttempt, p pluginEvidence, m MatchResult) error {
	if err := w.sources.Check(ctx, a.source.ID); err != nil {
		return err
	}
	now := w.opts.Now()
	status := pluginStatus(m)
	persist := func(batch, key string) error {
		return w.writer.MatchWrite(ctx, operations.Origin{Source: "curation"}, "", func(tx *sql.Tx, writer *curation.Writer) error {
			if err := writer.LockEditionReview(ctx, tx, e.ID); err != nil {
				return err
			}
			current, err := w.sources.LockPluginVersion(ctx, tx, a.source)
			if err != nil {
				return err
			}
			if !current {
				return errReleaseChanged
			}
			var generation int
			err = tx.QueryRowContext(ctx, `SELECT generation FROM curation_work_states WHERE target_id=$1 AND subject='plugin_release' AND input_digest=$2 AND status NOT IN ('done','matched')
 AND redo_requested_at IS NOT DISTINCT FROM $3::timestamptz
 AND `+pluginWorkMatchGateSQL+` FOR UPDATE`, e.ID, a.state.InputDigest, a.state.RedoRequestedAt).Scan(&generation)
			if errors.Is(err, sql.ErrNoRows) || err == nil && generation != a.state.Generation {
				return errReleaseChanged
			}
			if err != nil {
				return err
			}
			fresh, err := catalog.LoadCurationEvidence(ctx, tx, []string{e.ID}, w.writer.ArtworkExists)
			if err != nil {
				return err
			}
			if entry, ok := fresh[e.ID]; !ok || pluginLocalDigest(entry) != pluginLocalDigest(e) {
				return errReleaseChanged
			}
			if oldID, requested := a.run.RequerySources[a.source.ID]; requested {
				current, err := curation.PluginRequerySourceCurrent(ctx, tx, e.ID, a.source.ID, oldID)
				if err != nil {
					return err
				}
				if !current {
					return errPluginSourceChanged
				}
				if oldID != "" {
					return recordPluginRequery(ctx, tx, e, a.source.ID, oldID, m, now)
				}
			}
			search := pluginSearchSnapshot{Name: a.source.Name, Identity: a.snapshotIdentity(e), Version: a.source.PluginHash, Rule: PluginMatchRuleVersion, Status: status, Conflicts: m.Conflicts, Proof: p}
			if id := retainedPluginAlbum(fresh[e.ID], a.source.ID, m); id != "" {
				// 原对应继续持有字段与曲目。结果写入器按原对应取快照及操作编号。
				search.AlbumIDs, search.Proof, search.Conflicts = []string{id}, pluginEvidence{}, nil
				if _, err := storePluginSnapshot(ctx, tx, a.source.ID, "identification", e.ID, "plugin_search", search, now); err != nil {
					return err
				}
				a.cursor.Route = ""
				if err := a.finishMatch(ctx, tx); err != nil {
					return err
				}
				return curation.SaveReleaseMatchResult(ctx, tx, e.ID, curation.ReleaseMatchResult{Source: a.source.ID, Status: "matched", CheckedAt: &now, Reason: "already_matched"})
			}
			search.Proof.Albums = nil
			for _, album := range p.Albums {
				search.AlbumIDs = append(search.AlbumIDs, album.ID)
			}
			ref, err := storePluginSnapshot(ctx, tx, a.source.ID, "identification", e.ID, "plugin_search", search, a.fetched)
			if err != nil {
				return err
			}
			for _, album := range p.Albums {
				if a.offline {
					continue
				}
				snap, err := storePluginSnapshot(ctx, tx, a.source.ID, "release", album.ID, "album_tracks", album, a.fetched)
				if err != nil {
					return err
				}
				if m.Release != nil && m.Release.ID == album.ID {
					ref = snap
				}
			}
			if status == "matched" {
				ref.FileDigest = e.FileDigest
				if _, err := applyPluginMatch(ctx, tx, writer, fresh[e.ID], a.source, m, ref, ApplyOptions{Batch: batch, Key: key}); err != nil {
					return err
				}
				if err := a.finishMatch(ctx, tx); err != nil {
					return err
				}
			}
			reason := m.Rule
			if len(m.Conflicts) > 0 && status != "matched" {
				reason = m.Conflicts[0]
			}
			return curation.SaveReleaseMatchResult(ctx, tx, e.ID, curation.ReleaseMatchResult{Source: a.source.ID, Status: status, CheckedAt: &now, Reason: reason, Conflicts: m.Conflicts, Candidates: jsonValue(m.Candidates), SnapshotID: ref.ID, MultipleEditions: m.MultipleEditions, AcceptedDifferences: m.AcceptedDifferences})
		})
	}
	if status != "matched" || a.run.RequerySources[a.source.ID] != "" {
		return persist("", "")
	}
	u := unit{w: w, id: e.ID, subject: "plugin_release", generation: a.state.Generation, ruleVersion: PluginMatchRuleVersion, fixedGeneration: true}
	return u.writeInBatch(ctx, a.source.ID, persist)
}

func recordPluginRequery(ctx context.Context, tx *sql.Tx, e catalog.CurationEvidence, source, oldID string, m MatchResult, now time.Time) error {
	if m.Status != "matched" {
		return nil
	}
	var candidate Candidate
	if m.Release != nil {
		candidate = releaseCandidate(m.Method, *m.Release)
		candidate.Entity = "release"
	} else {
		candidate = recordingCandidates(m.Method, []sources.Recording{*m.Recording})[0]
		candidate.Entity = "recording"
	}
	candidate.Source = source
	if candidate.ExternalID == oldID {
		_, err := tx.ExecContext(ctx, `UPDATE curation_release_match_results SET checked_at=$3,status='matched',
 reason=CASE WHEN reason='requery_disagrees' THEN '' ELSE reason END,
 conflicts=CASE WHEN reason='requery_disagrees' THEN '{}' ELSE conflicts END,
 candidates=CASE WHEN reason='requery_disagrees' THEN '[]' ELSE candidates END
 WHERE release_id=$1 AND source=$2`, e.ID, source, now)
		return err
	}
	old := Candidate{Entity: candidate.Entity, Source: source, ExternalID: oldID, Title: e.Title, Artist: albumArtist(e), Method: "search"}
	if candidate.Entity == "recording" && len(e.Tracks) == 1 {
		old.Title, old.Artist = e.Tracks[0].Title, e.Tracks[0].Artist
	}
	_, err := tx.ExecContext(ctx, `UPDATE curation_release_match_results SET status='conflict',checked_at=$3,
 reason='requery_disagrees',conflicts='{requery_disagrees}',candidates=$4,snapshot_id=$5 WHERE release_id=$1 AND source=$2`,
		e.ID, source, now, jsonValue([]Candidate{old, candidate}), curation.DerivedKey(e.ID, digest([]string{source, oldID, candidate.ExternalID})))
	return err
}

func applyPluginMatch(ctx context.Context, tx *sql.Tx, w *curation.Writer, e catalog.CurationEvidence, plugin curation.SourceSettings, m MatchResult, ref curation.ReleaseFieldSnapshot, opt ApplyOptions) (MatchApplied, error) {
	var out MatchApplied
	batch, key := opt.Batch, opt.Key
	links := pluginLinks(e.ID, m)
	source := curation.Source{Kind: "source", Provider: plugin.ID, WriterLevel: catalog.LevelProgramExternal, BasisText: summaryBasis(i18n.Tf("%s %s，依据结构核对", "%s %s, matched by track structure", plugin.Name, links[0].ExternalID))}
	request := curation.LinkRequest{ReleaseID: e.ID, Source: source, ExternalSource: plugin.ID, Links: links, Method: "search", Confidence: "strong", RequireAll: true, BatchID: batch, Key: curation.DerivedKey(key, "links")}
	if opt.ConfirmedBy != "" {
		source.BasisText = summaryBasis(i18n.Tf("%s %s，人工选定", "%s %s, selected manually", plugin.Name, links[0].ExternalID))
		request.Source = source
		request.Key, request.ConfirmedBy, request.ConversationID = key, opt.ConfirmedBy, opt.ConversationID
	}
	request.External = pluginExternalSummary(e, m)
	link, err := w.ApplyLinks(ctx, request)

	if opt.ConfirmedBy == "" && failureCode(err) == "nothing_to_apply" {
		err = tx.QueryRowContext(ctx, `SELECT coalesce(operation_id::text,'') FROM external_links WHERE source=$1 AND object_type=$2 AND object_id=$3 AND external_id=$4`, plugin.ID, links[0].ObjectType, links[0].ObjectID, links[0].ExternalID).Scan(&link.OperationID)
	}
	if err != nil {
		return out, err
	}
	out.OperationID = link.OperationID
	out.OperationIDs = append(out.OperationIDs, link.OperationID)
	source.MatchOperationID = link.OperationID
	if m.Release == nil {
		return out, nil
	}
	source.Snapshot = &ref
	err = w.MatchFields(ctx, func(ctx context.Context, w *curation.Writer) error {
		if fields := pluginReleaseFields(e, m); len(fields) > 0 {
			applied, err := w.Apply(ctx, curation.Request{ConfirmedBy: opt.ConfirmedBy, ConversationID: opt.ConversationID, ReleaseID: e.ID, Source: source, Fields: fields, BatchID: batch, Key: curation.DerivedKey(key, "release_fields")})
			if err == nil {
				out.OperationIDs = append(out.OperationIDs, applied.OperationID)
			}
			if err != nil && failureCode(err) != "nothing_to_apply" {
				return err
			}
		}
		for _, r := range pluginTrackFields(e, m) {
			r.Source, r.BatchID, r.Key = source, batch, curation.DerivedKey(key, "track_fields/"+r.TrackID)
			r.ConfirmedBy, r.ConversationID = opt.ConfirmedBy, opt.ConversationID
			applied, err := w.ApplyTrack(ctx, r)
			if err == nil {
				out.OperationIDs = append(out.OperationIDs, applied.OperationID)
			} else if failureCode(err) != "nothing_to_apply" {
				return err
			}
		}
		return nil
	})
	return out, err
}

func pluginExternalSummary(e catalog.CurationEvidence, m MatchResult) curation.ExternalSummary {
	if r := m.Release; r != nil {
		return curation.ExternalSummary{Title: summaryText(r.Title), Artist: summaryText(credits(r.Artists)), Label: summaryText(externalLabel(r.Labels, false)), Date: r.Date, Country: r.Country, DiscCount: len(r.Media), TrackCount: r.TotalTracks, LocalDiscCount: len(e.DiscPositions()), LocalTrackCount: len(e.Tracks)}
	}
	return curation.ExternalSummary{Title: summaryText(m.Recording.Title), Artist: summaryText(credits(m.Recording.Artists))}
}

func pluginTrackFields(e catalog.CurationEvidence, m MatchResult) []curation.TrackRequest {
	remote := map[string]string{}
	for _, p := range m.Pairs {
		remote[p.TrackID] = p.RecordingID
	}
	local := map[string]catalog.CurationTrack{}
	for _, t := range e.Tracks {
		local[t.ID] = t
	}
	var requests []curation.TrackRequest
	for _, r := range planTrackFields(e, m) {
		t := local[r.TrackID]
		if t.TitleCorrected || t.TitleAutomatic || !t.TitlePlaceholder && !t.TitleInferred {
			delete(r.Fields, "title")
		}
		if t.ArtistCorrected || t.ArtistAutomatic || !t.ArtistPlaceholder {
			delete(r.Fields, "artist")
		}
		if len(r.Fields) == 0 {
			continue
		}
		r.ArtistCredit, r.ExpectedScan = nil, nil
		r.RecordingID = remote[r.TrackID]
		requests = append(requests, r)
	}
	return requests
}
