package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type ModelMatcher struct {
	db      *sql.DB
	writer  *curation.Writer
	sources *curation.Sources
}

func NewModelMatcher(db *sql.DB, writer *curation.Writer, sources *curation.Sources) *ModelMatcher {
	return &ModelMatcher{db: db, writer: writer, sources: sources}
}

type MatchChange = curation.MatchChange
type MatchPlan struct {
	Verification MatchVerification `json:"verification"`
	Changes      []MatchChange     `json:"changes"`
	Target       string            `json:"target"`
	write        matchWritePlan
	match        MatchResult
	item         curation.PendingItem
}
type ApplyOptions struct {
	// 管家写入复用持有发行锁的事务，提交由最外层负责。
	selectionTx       *sql.Tx
	groupChangeSource string
	checkSelection    func(context.Context, *sql.Tx) error
	// ApprovedReviewID 由后台的审查执行器传入。
	ApprovedReviewID string
	// Finish 在匹配结论的同一事务记录人工采纳及其操作编号。
	Finish                                                 func(context.Context, *sql.Tx, []string) error
	Source                                                 curation.Source
	Key, Batch, ConfirmedBy, PendingItemID, ConversationID string
}
type MatchApplied = curation.MatchApplied

func staleItem() error {
	return operations.Conflict("item_stale", i18n.T("待定项证据已变更。", "The evidence for the pending item has changed."))
}
func (m *ModelMatcher) evidence(ctx context.Context, q operations.Queryer, id string) (catalog.CurationEvidence, error) {
	var entries map[string]catalog.CurationEvidence
	var err error
	if q == m.db {
		entries, err = m.writer.LoadCurationEvidence(ctx, []string{id})
	} else {
		entries, err = catalog.LoadCurationEvidence(ctx, q, []string{id}, m.writer.ArtworkExists)
	}
	if err != nil {
		return catalog.CurationEvidence{}, err
	}
	e, ok := entries[id]
	if !ok {
		return e, staleItem()
	}
	return e, nil
}

// AnnotatePendingEvidence 为缺少完整本地证据的旧项补字段；只给完整指纹吻合的发行附上当前来源。
func (m *ModelMatcher) AnnotatePendingEvidence(ctx context.Context, items []curation.PendingItem) error {
	var ids, artistIDs []string
	var artistIndices, indices []int
	for i, item := range items {
		if item.Kind != "release_match" && item.Kind != "recording_match" && item.Kind != "artist_identity" {
			continue
		}
		var stored struct {
			Authenticity json.RawMessage
			Group        json.RawMessage `json:"release_group_match"`
		}
		if err := json.Unmarshal(item.Evidence, &stored); err != nil {
			return err
		}
		if stored.Authenticity == nil || item.Kind != "artist_identity" && stored.Group == nil {
			if item.Kind == "artist_identity" {
				artistIDs = append(artistIDs, item.ArtistID)
				artistIndices = append(artistIndices, i)
				continue
			}
			ids = append(ids, item.TargetID)
			indices = append(indices, i)
		}
	}
	if len(ids)+len(artistIDs) == 0 {
		return nil
	}
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if len(artistIDs) > 0 {
		page, err := artistMediaPage(ctx, tx, `SELECT unnest($1::uuid[])`, artistIDs)
		if err != nil {
			return err
		}
		byID := map[string]artistEvidence{}
		for _, e := range page {
			byID[e.ID] = e
		}
		for _, i := range artistIndices {
			item := &items[i]
			e, ok := byID[item.ArtistID]
			if !ok {
				continue
			}
			var stored map[string]json.RawMessage
			if err := json.Unmarshal(item.Evidence, &stored); err != nil {
				return err
			}
			if !sameArtistSamples(stored, e) {
				continue
			}
			stored["authenticity"] = jsonValue(e.sampleAuthenticity())
			item.Evidence = jsonValue(stored)
		}
	}
	if len(ids) == 0 {
		return tx.Commit()
	}
	entries, err := catalog.LoadCurationEvidence(ctx, tx, ids, m.writer.ArtworkExists)
	if err != nil {
		return err
	}
	states, err := curation.LoadWorkStates(ctx, tx, "release", ids)
	if err != nil {
		return err
	}
	for _, i := range indices {
		item := &items[i]
		e, ok := entries[item.TargetID]
		if !ok || ReleaseDigest(e) != item.InputDigest {
			continue
		}
		var matched struct{ Method string }
		state := states[item.TargetID]
		if state.InputDigest == item.InputDigest && len(state.Result) > 0 {
			if err := json.Unmarshal(state.Result, &matched); err != nil {
				return err
			}
		}
		var stored map[string]any
		if err := json.Unmarshal(item.Evidence, &stored); err != nil {
			return err
		}
		maps.Copy(stored, pendingMatchEvidence(e, matched.Method))
		item.Evidence = jsonValue(stored)
	}
	return tx.Commit()
}

func sameArtistSamples(stored map[string]json.RawMessage, current artistEvidence) bool {
	// JSONB 的空白与键顺序不代表样本变化。
	for name, now := range map[string]json.RawMessage{"albums": current.Albums, "tracks": current.Tracks, "names": jsonValue(current.Names)} {
		var before, after any
		if json.Unmarshal(stored[name], &before) != nil || json.Unmarshal(now, &after) != nil || !reflect.DeepEqual(before, after) {
			return false
		}
	}
	return true
}

func (m *ModelMatcher) Plan(ctx context.Context, item curation.PendingItem, externalID string) (MatchPlan, error) {
	if !uuid.Valid(externalID) {
		return MatchPlan{}, operations.Invalid("invalid_input", i18n.T("MusicBrainz 编号无效。", "The MusicBrainz ID is invalid."))
	}
	externalID = strings.ToLower(externalID)
	e, err := m.evidence(ctx, m.db, item.TargetID)
	if err != nil {
		return MatchPlan{}, err
	}
	if ReleaseDigest(e) != item.InputDigest {
		return MatchPlan{}, staleItem()
	}
	snapshot, err := m.modelRecordingSnapshot(ctx, e, item)
	if err != nil {
		return MatchPlan{}, err
	}
	match, err := m.readMatch(ctx, item.Kind, e, externalID, snapshot)
	if err != nil {
		return MatchPlan{}, err
	}
	if conflicts := linkConflicts(e, "release", e.ID, e.ExternalID, externalID); match.Mode == "album" && len(conflicts) > 0 {
		return MatchPlan{}, matchConflict(conflicts[0])
	}
	match, err = m.checkModelEditions(ctx, e, item, match)
	if err != nil {
		return MatchPlan{}, err
	}
	if err := supplementGroup(ctx, m.sources, "musicbrainz", &match); err != nil {
		return MatchPlan{}, err
	}
	p, err := planMatch(ctx, m.db, e, match)
	if err != nil {
		return MatchPlan{}, err
	}
	plan := MatchPlan{Verification: *match.Verification, write: p, match: match, item: item, Target: e.Title}
	before := e.ExternalID
	if match.Mode == "single" {
		before = e.Tracks[0].ExternalID
	}

	linked := 0
	trackLinks := map[string]string{}
	for _, t := range e.Tracks {
		trackLinks[t.ID] = t.ExternalID
	}
	for _, pair := range match.Pairs {
		existing := trackLinks[pair.TrackID]
		if conflicts := linkConflicts(e, "track", pair.TrackID, existing, pair.RecordingID); len(conflicts) > 0 {
			return MatchPlan{}, matchConflict(conflicts[0])
		}
		if existing != "" {
			linked++
		}
	}
	groupID := match.GroupID
	if match.Release != nil {
		groupID = match.Release.Group.ID
	}
	if p.group.result == "conflict" && groupID != "" && e.GroupExternalID != "" && e.GroupExternalID != groupID {
		return MatchPlan{}, matchConflict("existing_link")
	}
	if p.group.result == "suppressed" {
		return MatchPlan{}, matchConflict("suppressed")
	}
	if !linkNeeded(e, p.links.Links) {
		return MatchPlan{}, operations.Conflict("nothing_to_apply", i18n.T("已有相同的外部对应。", "The same external match already exists."))
	}
	if match.Level == "release_group" {
		plan.Changes = []MatchChange{{Field: "release_group_match", Before: optionalText(e.ReleaseGroupMatchID), After: groupID}}
		for _, track := range p.tracks {
			plan.Changes = append(plan.Changes, MatchChange{Field: "track_title/" + track.TrackID, Before: track.ExpectedScan["title"], After: track.Fields["title"].Value})
		}
	} else {
		plan.Changes = []MatchChange{{Field: "external_link", Before: optionalText(before), After: externalID}, {Field: "track_links", Before: linked, After: len(match.Pairs)}}
	}
	for _, field := range catalog.CorrectableFields {
		if intent, ok := p.fields[field.Name]; ok {
			var old any
			switch field.Name {
			case "title":
				old = e.Title
			case "album_artist":
				old = albumArtist(e)
			}
			plan.Changes = append(plan.Changes, MatchChange{Field: field.Name, Before: old, After: intent.Value})
		}
	}
	if p.group.link {
		plan.Changes = append(plan.Changes, MatchChange{Field: "group_external_link", Before: nil, After: groupID})
	}
	if p.group.joinID != "" {
		plan.Changes = append(plan.Changes, MatchChange{Field: "group", Before: e.GroupID, After: p.group.joinID})
	}
	return plan, nil
}
func optionalText(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func matchConflict(code string) error {
	return operations.Conflict(code, i18n.T("所选外部信息与本地曲目或已有对应冲突。", "The selected external information conflicts with local tracks or existing matches."))
}

func (m *ModelMatcher) readMatch(ctx context.Context, kind string, e catalog.CurationEvidence, id string, snapshot MatchSnapshot) (MatchResult, error) {
	e.Compilation = curation.CompilationEvidence(e)
	switch kind {
	case "recording_match":
		r := newMatch("single", "model")
		r.FoundViaHint = true
		if len(e.Tracks) != 1 {
			return r, matchConflict("track_count")
		}
		finder, ok := m.sources.RecordingFinder("musicbrainz")
		if !ok {
			return r, operations.Conflict("source_disabled", i18n.T("请先启用录音查询。", "Enable recording lookup first."))
		}
		rec, err := finder.RecordingByID(ctx, id)
		if err != nil {
			return r, err
		}
		if rec.ID != id {
			return r, matchConflict("external_id_mismatch")
		}
		r.Verification = verifyModelRecording(e, rec)
		r.AcceptedDifferences = r.Verification.AcceptedDifferences
		r.Rule, r.Level = r.Verification.Method, "recording"
		r.Status, r.Recording, r.Pairs = "matched", &rec, []TrackPair{{e.Tracks[0].ID, rec.ID}}
		return r, nil
	case "release_match":
		r := newMatch("album", "model")
		r.FoundViaHint = true
		finder, ok := m.sources.ReleaseFinder("musicbrainz")
		if !ok {
			return r, operations.Conflict("source_disabled", i18n.T("请先启用发行查询。", "Enable release lookup first."))
		}
		release, err := finder.ReleaseByID(ctx, id)
		if err != nil {
			return r, err
		}
		if release.ID != id {
			return r, matchConflict("external_id_mismatch")
		}
		c := modelAlbumComparison(e, release, snapshot)
		if slices.Contains(c.conflicts, "position_conflict") || slices.ContainsFunc(c.pairs, func(p TrackPair) bool { return p.RecordingID == "" }) {
			return r, matchConflict("position_conflict")
		}
		if !c.countEqual {
			local := curation.LocalSearchEvidence(e)
			if rule, n := partialAlbumRule(local, release, MatchSnapshot{}); rule != "" {
				paired := min(len(e.Tracks), n)
				r.Verification = &MatchVerification{Method: "album_structure", Direct: true, LocalTracks: len(e.Tracks), ExternalTracks: n,
					Comparable: paired, Within: paired, ComparableTrackTitles: paired, MatchedTrackTitles: paired,
					TitleMatch: c.titleMatch, ArtistMatch: c.artistMatch}
				r.Candidates = releaseCandidates("model", []sources.Release{release})
				r.Snapshot = MatchSnapshot{Method: "model"}
				return partialAlbumMatch(local, r), nil
			}
		}
		if slices.Contains(c.conflicts, "media_count_mismatch") {
			return r, matchConflict("media_count_mismatch")
		}
		if !c.countEqual || len(c.pairs) == 0 {
			return r, matchConflict("track_count")
		}
		r.Snapshot = snapshot
		r.Verification, err = m.verifyAlbum(ctx, e, release, c)
		if err != nil {
			return r, err
		}
		if !r.Verification.Direct && !r.Verification.Contradicted {
			return r, matchConflict("insufficient_corroboration")
		}
		r.AcceptedDifferences = r.Verification.AcceptedDifferences
		c.accepted = r.AcceptedDifferences
		if r.Verification.Direct && c.groupOnly() {
			if release.Group.ID == "" {
				return r, matchConflict("insufficient_corroboration")
			}
			return groupMatch(r, []sources.Release{release}, "structure"), nil
		}
		r.Rule, r.Level = r.Verification.Method, "release"
		r.Status, r.Release, r.Pairs = "matched", &release, c.pairs
		return r, nil
	default:
		return MatchResult{}, operations.Invalid("invalid_input", i18n.T("待定项种类无效。", "The pending item type is invalid."))
	}
}
func (m *ModelMatcher) Apply(ctx context.Context, plan MatchPlan, opt ApplyOptions) (MatchApplied, error) {
	p := plan.write
	if !uuid.Valid(opt.Key) || (opt.Source.Kind != "model" && opt.checkSelection == nil) || p.evidence.ID == "" || (opt.PendingItemID != "" && opt.PendingItemID != plan.item.ID) {
		return MatchApplied{}, operations.Invalid("invalid_input", i18n.T("匹配信息无效。", "The match information is invalid."))
	}
	proof := plan.match.Verification
	if proof != nil && proof.Contradicted {
		return MatchApplied{}, matchConflict("contradictory_evidence")
	}
	if opt.ConfirmedBy == "" && !proof.Direct {
		if !uuid.Valid(opt.ApprovedReviewID) {
			return MatchApplied{}, operations.Conflict("approval_required", i18n.T("此编号需要独立审查。", "This ID requires independent review."))
		}
		ctx = operations.WithReviewOrigin(ctx, opt.ApprovedReviewID, "approved")
	}
	conversation := opt.ConversationID
	if conversation == "" {
		conversation = plan.item.ConversationID
	}
	if opt.Source.Kind == "model" {
		opt.Source.WriterLevel = catalog.LevelModelExternal
	}
	if proof != nil && proof.Method != "" {
		opt.Source.BasisText = i18n.Text{}
		opt.Source.Basis = proof.Method
		p.links.Method = proof.Method
	}
	p.links.ApprovedReviewID = opt.ApprovedReviewID
	p.links.Source, p.links.ConversationID, p.links.ConfirmedBy = opt.Source, conversation, opt.ConfirmedBy
	checkCurrent := opt.checkSelection
	if checkCurrent == nil {
		checkCurrent = func(ctx context.Context, tx *sql.Tx) error {
			return curation.CheckMatchItem(ctx, tx, plan.item, conversation, opt.ConfirmedBy != "")
		}
	}
	// 目录锁内重读摘要；同键回放由操作日志先行处理。
	p.links.CheckEvidence = func(ctx context.Context, tx *sql.Tx) error {
		if err := checkCurrent(ctx, tx); err != nil {
			return err
		}
		e, err := m.evidence(ctx, tx, p.evidence.ID)
		if err != nil {
			return err
		}
		if e.FileDigest != p.evidence.FileDigest {
			return staleItem()
		}
		if ReleaseDigest(e) != plan.item.InputDigest {
			if opt.selectionTx != nil || !allMatchLinks(e, p.links.Links) {
				return staleItem()
			}
			expected := p.evidence
			expected.ExternalID, expected.ExternalGroupID = e.ExternalID, e.ExternalGroupID
			if plan.match.Level == "release_group" {
				expected.ReleaseGroupMatchID = e.ReleaseGroupMatchID
			}
			if p.group.link {
				expected.GroupExternalID = e.GroupExternalID
			}
			expected = afterProjectedArtists(expected, e)
			if len(expected.Tracks) != len(e.Tracks) {
				return staleItem()
			}
			for i := range expected.Tracks {
				expected.Tracks[i].ExternalID = e.Tracks[i].ExternalID
			}
			if ReleaseDigest(expected) != ReleaseDigest(e) {
				return staleItem()
			}
		}
		return nil
	}
	out := MatchApplied{OperationIDs: []string{}}
	write := func(ctx context.Context, step string, fn func(batch, key string) error) error {
		key := opt.Key
		if step != "links" {
			key = curation.DerivedKey(opt.Key, step)
		}
		err := fn(opt.Batch, key)
		if failureCode(err) == "nothing_to_apply" {
			return nil
		}
		return err
	}
	var q operations.Queryer = m.db
	if opt.selectionTx != nil {
		q = opt.selectionTx
	}
	group, err := writeMatch(ctx, q, m.writer, p, write, &out.OperationIDs)
	if err != nil {
		return MatchApplied{}, err
	}
	// 同版已具备程序归组或并入证据时，由程序队列在保存结论后处理。
	mergeDone := ""
	if edition := plan.match.Release; edition != nil {
		action, err := m.writer.ProgramMergePreview(ctx, *edition)
		if err != nil {
			return MatchApplied{}, err
		}
		if action == nil {
			if err := m.writer.DiscoverReleaseMerges(ctx, edition.ID, resourceRuleVersion); err != nil {
				return MatchApplied{}, err
			}
			mergeDone = "done"
		}
	}
	if len(out.OperationIDs) > 0 {
		out.OperationID = out.OperationIDs[0]
	}
	tx := opt.selectionTx
	if tx == nil {
		tx, err = m.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		if err != nil {
			return MatchApplied{}, err
		}
		defer tx.Rollback()
	}
	if err := checkCurrent(ctx, tx); err != nil {
		if opt.ConfirmedBy == "" && failureCode(err) == "item_stale" {
			// 同会话同键的治理操作已经回放；原项已成功结清时直接返回原操作，保留其后的新结论。
			var completed bool
			if lookupErr := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_pending_items p JOIN operations o
 ON o.target_id=p.target_id AND o.idempotency_key=$3 AND o.origin->>'conversation_id'=$2
 WHERE p.id=$1 AND p.status='resolved' AND p.resolution='model_matched' AND p.conversation_id::text=$2)`, plan.item.ID, conversation, opt.Key).Scan(&completed); lookupErr != nil {
				return MatchApplied{}, lookupErr
			}
			if completed {
				return out, nil
			}
		}
		return MatchApplied{}, err
	}
	fresh, err := m.evidence(ctx, tx, p.evidence.ID)
	if err != nil {
		return MatchApplied{}, err
	}
	conclusion := outcome{status: "matched", group: group, match: plan.match, releaseFields: p.fields, snapshotID: p.snapshotID, trackRequests: p.tracks, releaseMerge: mergeDone}
	if opt.selectionTx != nil {
		conclusion.provider = opt.Source.Provider
	}
	digest := ReleaseDigest(fresh)
	before := p.evidence
	if opt.selectionTx != nil && group == "joined" && fresh.GroupID == p.group.joinID && fresh.GroupChangeSource == opt.groupChangeSource {
		before.GroupID, before.GroupChangeSource, before.GroupExternalID = fresh.GroupID, fresh.GroupChangeSource, fresh.GroupExternalID
	}
	if fresh.FileDigest != p.evidence.FileDigest || !allMatchLinks(fresh, p.links.Links) || ReleaseDigest(afterMatch(before, fresh, conclusion)) != digest {
		return MatchApplied{}, staleItem()
	}
	if plan.match.Method == "model" && plan.match.Snapshot.hasRecordingLookups() {
		conclusion.recordingSnapshotDigest = recordingSnapshotDigest(digest, fresh.FileDigest)
	}
	states, err := curation.LoadWorkStates(ctx, tx, "release", []string{fresh.ID})
	if err != nil {
		return MatchApplied{}, err
	}
	state := states[fresh.ID]
	if opt.selectionTx != nil || state.Status != "matched" || state.InputDigest != digest {
		state.Generation++
		state.Attempts++
	}
	state.Subject, state.TargetID, state.RuleVersion = "release", fresh.ID, MatchRuleVersion
	releaseInputs(fresh).record(&state)
	state.MatchRuleVersion, state.RequeryMatchVersion = MatchRuleVersion, 0
	state.Status, state.InputDigest, state.Result = "matched", digest, releaseResult(conclusion)
	state.AlbumTypeVersion = AlbumTypeRuleVersion
	state.RetryCount, state.NextAttemptAt = 0, nil
	checked := time.Now().UTC()
	if opt.ConfirmedBy == "" && plan.match.reviewEdition() {
		next := checked.Add(editionReviewInterval)
		state.NextAttemptAt = &next
	}
	if err := curation.SaveReleaseMatchResult(ctx, tx, fresh.ID, curation.ReleaseMatchResult{SnapshotID: p.snapshotID, Source: "musicbrainz", Status: "matched", CheckedAt: &checked, AcceptedDifferences: plan.match.AcceptedDifferences, FoundViaHint: plan.match.FoundViaHint, MultipleEditions: plan.match.MultipleEditions}); err != nil {
		return MatchApplied{}, err
	}
	if err := curation.SaveWorkState(ctx, tx, state); err != nil {
		return MatchApplied{}, err
	}
	if err := saveNameDifferences(ctx, tx, fresh, plan.match); err != nil {
		return MatchApplied{}, err
	}
	if opt.ConfirmedBy == "" {
		if err := curation.FinishFactualSuggestions(ctx, tx, plan.item.ID, conversation); err != nil {
			return MatchApplied{}, err
		}
		if err := curation.ResolvePendingItem(ctx, tx, plan.item.ID, conversation, "model_matched"); err != nil {
			return MatchApplied{}, err
		}
	}
	if opt.Finish != nil {
		if err := opt.Finish(ctx, tx, out.OperationIDs); err != nil {
			return MatchApplied{}, err
		}
	}
	if opt.selectionTx != nil {
		return out, nil
	}
	return out, tx.Commit()
}

func allMatchLinks(e catalog.CurationEvidence, links []curation.LinkIntent) bool {
	tracks := map[string]string{}
	for _, t := range e.Tracks {
		tracks[t.ID] = t.ExternalID
	}
	for _, l := range links {
		var current string
		switch l.ObjectType {
		case "release":
			current = e.ExternalID
		case "release_group_match":
			current = e.ReleaseGroupMatchID
		case "release_group":
			current = e.GroupExternalID
		case "track":
			current = tracks[l.ObjectID]
		}
		if current != l.ExternalID {
			return false
		}
	}
	return true
}

type confirmedLocalNames struct {
	Title  string `json:"title,omitempty"`
	Artist string `json:"artist,omitempty"`
}

// 已采纳的匹配分多条受治理操作写入。快照只保存重放所需的候选、对应与可变证据，
// 曲库路径等未改动证据重读后用原 input_digest 核对。
type confirmedMatch struct {
	FileDigest                                                               string            `json:"file_digest,omitempty"`
	OriginalScanArtists                                                      map[string]string `json:"original_scan_artists,omitempty"`
	FieldSnapshotID                                                          string            `json:"field_snapshot_id,omitempty"`
	FieldSnapshotTime                                                        *time.Time        `json:"field_snapshot_time,omitempty"`
	Match                                                                    MatchResult
	Links                                                                    []curation.LinkIntent
	External                                                                 curation.ExternalSummary
	GroupResult, JoinID                                                      string
	LinkGroup                                                                bool
	GroupID, GroupExternalID, GroupChangeSource, ExternalID, ExternalGroupID string
	ReleaseGroupMatchID                                                      string
	LocalNames                                                               *confirmedLocalNames           `json:"local_names,omitempty"`
	TrackLocalNames                                                          map[string]confirmedLocalNames `json:"track_local_names,omitempty"`
	TrackExternalIDs                                                         []string
	Automatic                                                                map[string]bool
}

func (p MatchPlan) ConfirmationSnapshot() ([]byte, error) {
	e := p.write.evidence
	s := confirmedMatch{FileDigest: e.FileDigest, Match: p.match, Links: p.write.links.Links, External: p.write.links.External,
		GroupResult: p.write.group.result, JoinID: p.write.group.joinID, LinkGroup: p.write.group.link,
		GroupID: e.GroupID, GroupExternalID: e.GroupExternalID, GroupChangeSource: e.GroupChangeSource,
		ExternalID: e.ExternalID, ExternalGroupID: e.ExternalGroupID, ReleaseGroupMatchID: e.ReleaseGroupMatchID, Automatic: e.Automatic}
	if p.write.snapshotID != "" {
		s.FieldSnapshotID = p.write.snapshotID
		s.FieldSnapshotTime = &p.write.snapshotFetchedAt
	}
	if e.LocalTitle != "" || e.LocalArtist != "" {
		s.LocalNames = &confirmedLocalNames{e.LocalTitle, e.LocalArtist}
	}
	for _, track := range e.Tracks {
		s.TrackExternalIDs = append(s.TrackExternalIDs, track.ExternalID)
		if usesScanArtist(track) && metadata.CanonicalTrackArtist(track.Artist) != track.Artist {
			if s.OriginalScanArtists == nil {
				s.OriginalScanArtists = make(map[string]string)
			}
			s.OriginalScanArtists[track.ID] = track.Artist
		}
		if track.LocalTitle != "" || track.LocalArtist != "" {
			if s.TrackLocalNames == nil {
				s.TrackLocalNames = make(map[string]confirmedLocalNames)
			}
			s.TrackLocalNames[track.ID] = confirmedLocalNames{track.LocalTitle, track.LocalArtist}
		}
	}
	return json.Marshal(s)
}

// ResumeConfirmation 只用于首条操作已经按原采纳键落库之后；按原方案重放余下步骤。
func (m *ModelMatcher) ResumeConfirmation(ctx context.Context, item curation.PendingItem, raw []byte) (MatchPlan, error) {
	var s confirmedMatch
	if err := json.Unmarshal(raw, &s); err != nil {
		return MatchPlan{}, err
	}
	if err := m.sources.Check(ctx, "musicbrainz"); err != nil {
		return MatchPlan{}, err
	}
	fresh, err := m.evidence(ctx, m.db, item.TargetID)
	if err != nil {
		return MatchPlan{}, err
	}
	if (s.FileDigest != "" && fresh.FileDigest != s.FileDigest) || len(fresh.Tracks) != len(s.TrackExternalIDs) || !allMatchLinks(fresh, s.Links) {
		return MatchPlan{}, staleItem()
	}
	before := fresh
	before.GroupID, before.GroupExternalID, before.GroupChangeSource = s.GroupID, s.GroupExternalID, s.GroupChangeSource
	before.ReleaseGroupMatchID = s.ReleaseGroupMatchID
	before.ExternalID, before.ExternalGroupID, before.Automatic = s.ExternalID, s.ExternalGroupID, s.Automatic
	if s.LocalNames != nil {
		before.LocalTitle, before.LocalArtist = s.LocalNames.Title, s.LocalNames.Artist
	}
	before.Tracks = slices.Clone(fresh.Tracks)
	for i, id := range s.TrackExternalIDs {
		t := &before.Tracks[i]
		t.ExternalID = id
		if original, ok := s.OriginalScanArtists[t.ID]; ok {
			if !usesScanArtist(*t) {
				return MatchPlan{}, staleItem()
			}
			t.Artist, t.ScanArtist, t.EffectiveArtist = original, original, original
		}
		if names, ok := s.TrackLocalNames[t.ID]; ok {
			t.LocalTitle, t.LocalArtist = names.Title, names.Artist
		}
	}
	if ReleaseDigest(before) != item.InputDigest {
		return MatchPlan{}, staleItem()
	}
	group := s.GroupResult
	if s.LinkGroup {
		group = "linked"
	}
	if s.JoinID != "" && fresh.GroupID == s.JoinID {
		group = "joined"
	}
	write := matchWritePlan{evidence: before, group: groupPlan{result: s.GroupResult, joinID: s.JoinID, link: s.LinkGroup},
		links: curation.LinkRequest{ReleaseID: item.TargetID, ExternalSource: "musicbrainz", Method: s.Match.Method, Confidence: "certain", External: s.External, Links: s.Links}}
	if s.Match.Release != nil {
		if err := write.planSnapshot(ctx, m.db, s.Match); err != nil {
			return MatchPlan{}, err
		}
		if s.FieldSnapshotTime != nil && (s.FieldSnapshotID != write.snapshotID || !s.FieldSnapshotTime.Equal(write.snapshotFetchedAt)) {
			return MatchPlan{}, staleItem()
		}
	} else if s.Match.Level == "release_group" {
		write.fields = groupFields(before, s.Match)
	}
	if s.Match.Release == nil && s.Match.canFillTrackFields() {
		write.tracks = planTrackFields(before, s.Match)
		write.trackTitleSource = s.Match.RepresentativeID
	}
	if ReleaseDigest(afterMatch(before, fresh, outcome{match: s.Match, group: group, releaseFields: write.fields, trackRequests: write.tracks})) != ReleaseDigest(fresh) {
		return MatchPlan{}, staleItem()
	}
	var verification MatchVerification
	if s.Match.Verification != nil {
		verification = *s.Match.Verification
	}
	return MatchPlan{Verification: verification, match: s.Match, write: write, item: item}, nil
}
