package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func (m *ModelMatcher) SelectMatch(ctx context.Context, id, actor, key string, in curation.MatchChoice) (curation.ReleaseMatchResult, error) {
	var out curation.ReleaseMatchResult
	if !uuid.Valid(id) || !uuid.Valid(key) || !uuid.Valid(in.ExternalID) || !uuid.Valid(in.SnapshotID) || in.Source != apicontract.MusicBrainz {
		return out, operations.Invalid("invalid_input", "选择参数无效")
	}
	// 在多步治理操作之间串行化同张发行的选择。事务关闭自动释放锁。
	serial, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer serial.Rollback()
	if err := lockMatchSelection(ctx, serial, id); err != nil {
		return out, err
	}
	var raw, candidates []byte
	var snapshot, status, files string
	var state []byte
	err = serial.QueryRowContext(ctx, `SELECT coalesce(m.snapshot_id::text,''),m.status,m.selection,m.candidates,s.file_digest,s.result FROM curation_release_match_results m JOIN curation_work_states s ON s.subject='release' AND s.target_id=m.release_id JOIN curation_eligible_releases e ON e.id=s.target_id WHERE m.release_id=$1 AND m.source=$2 AND s.file_digest=curation_release_file_digest(m.release_id)`, id, in.Source).Scan(&snapshot, &status, &raw, &candidates, &files, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return out, staleItem()
	}
	if err != nil {
		return out, err
	}
	readResult := func() (curation.ReleaseMatchResult, error) {
		rows, err := m.writer.ReleaseMatchResults(ctx, id)
		for _, r := range rows {
			if r.Source == in.Source {
				return r, nil
			}
		}
		return out, err
	}
	var saved struct {
		Key        string
		SnapshotID string `json:"snapshot_id"`
		Input      string
		Plan       json.RawMessage
		curation.MatchSelection
	}
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &saved); err != nil {
			return out, err
		}
		if saved.Key != key || saved.SnapshotID != in.SnapshotID || saved.ExternalID != in.ExternalID || saved.SelectedBy != actor {
			return out, staleItem()
		}
		if status == "matched" {
			result, err := readResult()
			if err == nil && result.Selection == nil {
				return out, staleItem()
			}
			return result, err
		}
	}
	if status != "conflict" || snapshot != in.SnapshotID {
		return out, staleItem()
	}
	var rows []Candidate
	if err = json.Unmarshal(candidates, &rows); err != nil {
		return out, err
	}
	var selected Candidate
	for _, c := range rows {
		if c.ExternalID == in.ExternalID {
			selected = c
			break
		}
	}
	if selected.ExternalID == "" {
		return out, staleItem()
	}
	var plan MatchPlan
	if len(saved.Plan) > 0 {
		plan, err = m.ResumeConfirmation(ctx, curation.PendingItem{TargetID: id, InputDigest: saved.Input}, saved.Plan)
	} else {
		var stored struct {
			Snapshot MatchSnapshot `json:"match_snapshot"`
		}
		if err = json.Unmarshal(state, &stored); err != nil {
			return out, err
		}
		e, err := m.evidence(ctx, m.db, id)
		if err != nil {
			return out, err
		}
		selected.Source = in.Source
		plan, err = m.prepareSelected(ctx, e, selected, stored.Snapshot, false)
		if err != nil {
			return out, err
		}
	}
	if err != nil {
		return out, err
	}
	plan.write.links.RequireAll = true
	proof, err := plan.ConfirmationSnapshot()
	if err != nil {
		return out, err
	}
	receipt := jsonValue(map[string]any{"external_id": in.ExternalID, "selected_by": actor, "snapshot_id": snapshot, "key": key, "input": plan.item.InputDigest, "plan": json.RawMessage(proof)})
	source := curation.Source{WriterLevel: catalog.LevelProgramExternal, Kind: "source", Provider: in.Source, Basis: "人工选定并通过 MusicBrainz 结构核对"}
	opt := ApplyOptions{Key: key, ConfirmedBy: actor, Source: source}
	opt.checkSelection = func(ctx context.Context, tx *sql.Tx) error {
		// 第一个治理操作与重放方案同事务保存；其他候选不能接管半完成的操作。
		res, err := tx.ExecContext(ctx, `UPDATE curation_release_match_results SET selection=coalesce(selection,$5::jsonb)
 WHERE release_id=$1 AND source=$2 AND snapshot_id=$3 AND status='conflict' AND curation_release_file_digest(release_id)=$4
 AND NOT EXISTS (SELECT FROM curation_active_match_dismissals WHERE release_id=$1 AND source=$2)
 AND (selection IS NULL OR selection->>'key'=$6)`, id, in.Source, snapshot, files, receipt, key)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return staleItem()
		}
		return err
	}
	opt.Finish = func(ctx context.Context, tx *sql.Tx, ids []string) error {
		saved := map[string]any{"external_id": in.ExternalID, "selected_by": actor, "selected_at": time.Now().UTC(), "operation_ids": ids, "key": key, "snapshot_id": snapshot}
		_, err := tx.ExecContext(ctx, `UPDATE curation_release_match_results SET selection=$3,snapshot_id=coalesce(snapshot_id,$4::uuid) WHERE release_id=$1 AND source=$2`, id, in.Source, jsonValue(saved), snapshot)
		if err != nil {
			return err
		}
		for _, kind := range []string{"release_match", "recording_match"} {
			if err := curation.ResolvePendingItems(ctx, tx, id, kind, "user_selected"); err != nil {
				return err
			}
		}
		return nil
	}
	if _, err = m.Apply(ctx, plan, opt); err != nil {
		return out, err
	}
	return readResult()
}

func lockMatchSelection(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,1))`, id)
	return err
}

func (m *ModelMatcher) prepareSelected(ctx context.Context, e catalog.CurationEvidence, selected Candidate, snapshot MatchSnapshot, external bool) (MatchPlan, error) {
	f, ok := m.sources.ReleaseFinder(selected.Source)
	if !ok && selected.Entity != "recording" {
		return MatchPlan{}, sources.ErrUnavailable
	}
	rf, _ := m.sources.RecordingFinder(selected.Source)
	mode := "album"
	if selected.Entity == "recording" {
		mode = "single"
	}
	selected.Release = nil
	proofEvidence := e
	checkSnapshot := snapshot
	if external {
		e.Compilation = curation.CompilationEvidence(e)
		proofEvidence = curation.LocalSearchEvidence(e)
		if !snapshot.NameOnlyArtist && proofEvidence.ArtistMBID == "" && !proofEvidence.ArtistPlaceholder {
			if a, ok := snapshot.Artists[snapshot.ArtistID]; ok && a.ID == snapshot.ArtistID && artistNamed(a, albumArtist(proofEvidence)) {
				proofEvidence.ArtistMBID = a.ID
			}
		}
		// 完整曲表只采用当前详情及同一批文件的核对证据。
		checkSnapshot = MatchSnapshot{
			Method: snapshot.Method, RecordingIDs: snapshot.RecordingIDs, FormatRelaxed: snapshot.FormatRelaxed,
			TagArtist: snapshot.TagArtist, TagReleaseID: snapshot.TagReleaseID,
			CandidateSetComplete: snapshot.CandidateSetComplete, Unverified: snapshot.Unverified,
		}
	}
	match, err := checkHintCandidate(ctx, proofEvidence, mode, &selected, selected.Method, curation.JudgeGroup{}, checkSnapshot, f, rf, false)
	if err != nil {
		return MatchPlan{}, err
	}
	if slices.Contains(match.Conflicts, "external_id_mismatch") {
		return MatchPlan{}, selectedMismatch(proofEvidence, selected, match.Conflicts, checkSnapshot, partialMismatch{})
	}
	item := curation.PendingItem{TargetID: e.ID, InputDigest: ReleaseDigest(e)}
	if external && selected.Release != nil && match.Candidates[0].TrackCount != len(e.Tracks) {
		candidate := match.Candidates[0]
		group, err := selectedSubsetMatch(proofEvidence, candidate, snapshot, match)
		if err != nil && hasLocalMatchNames(e) {
			// 标识路径使用扫描与人工证据；名字路径还可使用本地整理值。
			if raw, rawErr := selectedSubsetMatch(e, candidate, snapshot, match); rawErr == nil {
				group, err = raw, nil
			}
		}
		if err != nil {
			return MatchPlan{}, err
		}
		links := groupMatchLinks(e, group)
		links.RequireAll = true
		return MatchPlan{write: matchWritePlan{evidence: e, links: links}, match: group, item: item, Target: e.Title}, nil
	}
	if external && match.Status != "matched" && selected.Release != nil {
		if hasLocalMatchNames(e) {
			if raw := decideAlbum(e, "search", []sources.Release{*selected.Release}, checkSnapshot); raw.Status == "matched" {
				proofEvidence, match = e, raw
			}
		}
		if match.Status != "matched" {
			if checked := selectedIdentifierMatch(e, *selected.Release, checkSnapshot); checked.Status == "matched" {
				proofEvidence, match = e, checked
				match.Method = "search"
			}
		}
	}
	if match.Status != "matched" || match.Level == "artist" || !external && match.Level == "release_group" {
		if !external && match.Level == "release_group" {
			return MatchPlan{}, operations.Conflict("insufficient_corroboration", "曲表只能确认发行组，无法确认选中的具体版本。请用该版本的 MusicBrainz 编号建立组级对应")
		}
		rejection := selectedMismatch(proofEvidence, selected, match.Conflicts, checkSnapshot, partialMismatch{})
		if !external {
			rejection.Code = "insufficient_corroboration"
		}
		return MatchPlan{}, rejection
	}
	if external && selected.Release != nil {
		var positions comparison
		positions.compareTracks(proofEvidence, "model", *selected.Release)
		if slices.Contains(positions.conflicts, "position_conflict") {
			return MatchPlan{}, selectedMismatch(proofEvidence, selected, []string{"position_conflict"}, checkSnapshot, partialMismatch{})
		}
		if slices.ContainsFunc(match.Pairs, func(p TrackPair) bool { return p.RecordingID == "" }) {
			if selected.Release.Group.ID == "" {
				return MatchPlan{}, selectedMismatch(proofEvidence, selected, []string{"missing_recording", "missing_group"}, checkSnapshot, partialMismatch{})
			}
			match = groupMatch(match, []sources.Release{*selected.Release}, "structure")
			match.Release, match.Pairs = nil, nil
		}
	}
	if external && match.Release != nil {
		match.Verification = match.Candidates[0].Verification
		if match.Verification.Contradicted {
			return MatchPlan{}, selectedMismatch(proofEvidence, selected, match.Verification.Conflicts, checkSnapshot, partialMismatch{})
		}
		// 点名的地区版已逐轨核实；其余版本照常检查同组歧义。
		if !barcodeMismatch(e.Barcodes, match.Release.Barcode) {
			match, err = m.checkModelEditions(ctx, proofEvidence, item, match)
			if err != nil {
				return MatchPlan{}, err
			}
			if match.Level == "release_group" {
				match.Verification = nil
			}
		}
	}
	if external {
		if err := supplementGroup(ctx, m.sources, selected.Source, &match); err != nil {
			return MatchPlan{}, err
		}
	}
	p, err := planMatch(ctx, m.db, e, match)
	if err != nil {
		return MatchPlan{}, err
	}
	p.links.RequireAll = true
	return MatchPlan{write: p, match: match, item: item, Target: e.Title}, nil
}

func hasLocalMatchNames(e catalog.CurationEvidence) bool {
	return e.LocalTitle != "" || e.LocalArtist != "" || slices.ContainsFunc(e.Tracks, func(t catalog.CurationTrack) bool { return t.LocalTitle != "" || t.LocalArtist != "" })
}

// 名字核对不足时，已有版本标识可以按后台同一条规则重新核对本次详情。
func selectedIdentifierMatch(e catalog.CurationEvidence, r sources.Release, snapshot MatchSnapshot) MatchResult {
	rows := []sources.Release{r}
	if ids := tags(e.Tracks, "mb_release"); len(ids) == 1 && ids[0] == r.ID {
		return decideAlbum(e, "tag_id", rows, snapshot)
	}
	if tocs := DiscTOCs(e); len(tocs) > 0 && !slices.ContainsFunc(tocs, func(toc sources.DiscTOC) bool {
		id, err := musicbrainz.DiscID(toc)
		return err != nil || !slices.ContainsFunc(r.Media, func(m sources.Medium) bool { return slices.Contains(m.DiscIDs, id) })
	}) {
		return decideAlbum(e, "disc_id", rows, snapshot)
	}
	q := curation.ReleaseSearch{Barcodes: e.SearchBarcodes(), CatalogNumber: e.Authenticity["catalog_number"].SearchValue(e.CatalogNumber), Label: e.Authenticity["label"].SearchValue(e.Label)}
	if hits, method := identifierHits(q, rows); len(hits) > 0 {
		return decideAlbum(e, method, rows, snapshot)
	}
	if snapshot.CandidateSetComplete && !snapshot.Unverified && len(snapshot.RecordingIDs) > 0 && (snapshot.Method == "acoustid" || snapshot.Method == "isrc") {
		return decideAlbum(e, snapshot.Method, rows, snapshot)
	}
	return MatchResult{}
}
