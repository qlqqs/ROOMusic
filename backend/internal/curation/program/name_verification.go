package program

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 同一套比较从实际曲目和发行资料得出可纠正的字段。提案不能提供身份、结构或外部值。
type featuredNameEvidence struct {
	original, credit string
}

func structuralNameValues(ctx context.Context, q operations.Queryer, e catalog.CurationEvidence, m MatchResult) ([]curation.VerificationCandidate, error) {
	var featured map[string]featuredNameEvidence
	if slices.ContainsFunc(e.Tracks, func(t catalog.CurationTrack) bool { return len(metadata.TitleFeaturedArtists(t.ScanTitle)) > 0 }) {
		rows, err := q.QueryContext(ctx, `SELECT t.id::text,o.value,t.scan_tags->>'title_featured_artist'
 FROM tracks t JOIN media m ON m.id=t.medium_id JOIN track_observations o ON o.track_id=t.id AND o.field_name='artist'
 WHERE m.release_id=$1 AND t.scan_tags ? 'title_featured_artist'`, e.ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		featured = make(map[string]featuredNameEvidence)
		for rows.Next() {
			var id string
			var f featuredNameEvidence
			if err = rows.Scan(&id, &f.original, &f.credit); err != nil {
				return nil, err
			}
			featured[id] = f
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	return matchNameValues(e, m, false, featured), nil
}

func matchNameValues(e catalog.CurationEvidence, m MatchResult, all bool, featured map[string]featuredNameEvidence) []curation.VerificationCandidate {
	if m.Status != "matched" || m.Level == "artist" {
		return nil
	}
	if m.Level == "release_group" {
		if all && m.GroupID != "" && e.ReleaseGroupMatchID == m.GroupID && m.GroupTitle != "" {
			return []curation.VerificationCandidate{{ReleaseID: e.ID, Field: apicontract.MatchedNameTitle, Before: e.Title, After: m.GroupTitle, ExternalID: m.GroupID, ExternalType: "release_group"}}
		}
		if v := groupTitleCandidate(e, m.GroupID, m.GroupTitle); v != nil {
			return []curation.VerificationCandidate{*v}
		}
		return nil
	}
	var values []curation.VerificationCandidate
	add := func(track, field, old, value, external string, auth metadata.Authenticity, protected bool) {
		if value != "" && (all || !protected && auth == metadata.Real && old != "") {
			v := curation.VerificationCandidate{ReleaseID: e.ID, TrackID: track, Field: field, Before: old, After: value, Structure: true, ExternalID: external, ExternalValue: value}
			if !all {
				v = v.WithPatchedName()
			}
			values = append(values, v)
		}
	}
	recordings := map[string]sources.Track{}
	var pairs []TrackPair
	if r := m.Release; r != nil {
		var c comparison
		c.compareRelease(e, "model", *r)
		c.compareTracks(e, "model", *r)
		check := m.Verification
		if check == nil {
			check = verifyAlbum(e, *r, c)
		}
		if !c.countEqual || !c.durationsOK || len(c.conflicts) > 0 || check.Contradicted {
			return nil
		}
		pairs = c.pairs
		if e.ExternalID != r.ID {
			return nil
		}
		add("", apicontract.MatchedNameTitle, e.Title, r.Title, r.ID, e.Authenticity["title"], e.Corrected["title"] || e.Automatic["title"])
		add("", apicontract.MatchedNameAlbumArtist, e.AlbumArtist, credits(r.Artists), r.ID, e.Authenticity["album_artist"], e.Corrected["album_artist"] || e.Automatic["album_artist"])
		for _, disc := range r.Media {
			for _, t := range disc.Tracks {
				recordings[t.RecordingID] = t
			}
		}
	} else if r := m.Recording; r != nil && len(e.Tracks) == 1 {
		t := e.Tracks[0]
		credit := matchingTrackCredit(t)
		if f, ok := featured[t.ID]; ok {
			credit = trackMatchCredit{artist: f.original, guests: metadata.MissingFeaturedArtists(f.original, metadata.CanonicalArtistNames(f.credit))}
		}
		check := compareRecording(e, *r, "model", credit)
		// 已对应的录音允许核对主艺人的小幅拼写差异；曲名、时长和标识仍须吻合。
		if check.Contradicted && !(len(credit.guests) > 0 && t.ExternalID != "" && t.ExternalID == r.ID &&
			check.TitleMatch && check.Within == 1 && slices.Equal(check.Conflicts, []string{"artist_mismatch"}) &&
			(curation.VerificationCandidate{Before: credit.artist, After: credits(credit.external(r.Artists))}).NearbyName()) {
			return nil
		}
		pairs = []TrackPair{{e.Tracks[0].ID, r.ID}}
		recordings[r.ID] = sources.Track{RecordingID: r.ID, Title: r.Title, Artists: r.Artists}
	} else {
		return nil
	}
	byTrack := map[string]string{}
	for _, p := range pairs {
		byTrack[p.TrackID] = p.RecordingID
	}
	for _, t := range e.Tracks {
		ext, ok := recordings[byTrack[t.ID]]
		if !ok || t.ExternalID != ext.RecordingID {
			continue
		}
		add(t.ID, apicontract.MatchedNameTitle, t.Title, cmp.Or(ext.Title, ext.RecordingTitle), ext.RecordingID, t.Authenticity["title"], t.TitleCorrected || t.TitleAutomatic)
		external := credits(ext.Artists)
		f, hasGuests := featured[t.ID]
		if hasGuests && (sameArtist(f.original, external) || sameArtist(t.Artist, external)) {
			continue
		}
		local, suffix := t.Artist, ""
		if hasGuests {
			var externalNames []string
			for _, a := range ext.Artists {
				externalNames = append(externalNames, a.Name)
			}
			guests := metadata.MissingFeaturedArtists(f.original, metadata.CanonicalArtistNames(f.credit))
			if missing := metadata.MissingFeaturedArtists(strings.Join(externalNames, " / "), guests); len(missing) > 0 {
				local = f.original
				suffix = " feat. " + metadata.NormalizeValue(strings.Join(missing, " / "))
			}
		}
		start := len(values)
		add(t.ID, apicontract.MatchedNameArtist, local, external, ext.RecordingID, t.Authenticity["artist"], t.ArtistCorrected || t.ArtistAutomatic)
		if suffix != "" && len(values) > start {
			// 只对原署名纠错；核对与撤销仍以含曲名嘉宾的完整现值为准。
			v := &values[start]
			v.Before = t.Artist
			v.TitleFeaturedSuffix = suffix
			v.After = metadata.NormalizeValue(v.After + suffix)
		}
	}
	return values
}

func groupTitleCandidate(e catalog.CurationEvidence, id, title string) *curation.VerificationCandidate {
	if id == "" || id != e.ReleaseGroupMatchID || looseKey(title) == "" || sameText(e.Title, title) ||
		e.Authenticity["title"] != metadata.Real || e.Title == "" || e.Corrected["title"] || e.Automatic["title"] {
		return nil
	}
	v := curation.VerificationCandidate{ReleaseID: e.ID, Field: apicontract.MatchedNameTitle, Before: e.Title,
		ExternalType: "release_group", ExternalID: id, ExternalValue: title, Structure: true}.WithPatchedName()
	return &v
}

func nameSourceOperation(ctx context.Context, q operations.Queryer, v curation.VerificationCandidate) (string, error) {
	target, id := v.NameLinkTarget()
	var op string
	err := q.QueryRowContext(ctx, `SELECT operation_id::text FROM external_links WHERE source='musicbrainz' AND object_type=$1 AND object_id=$2 AND external_id=$3`, target, id, v.ExternalID).Scan(&op)
	return op, err
}

func saveNameDifferences(ctx context.Context, tx *sql.Tx, e catalog.CurationEvidence, m MatchResult) error {
	if err := saveMatchNames(ctx, tx, e, m); err != nil {
		return err
	}
	values, err := structuralNameValues(ctx, tx, e, m)
	if err != nil {
		return err
	}
	for _, v := range values {
		compared := v.ExternalValue
		if v.TitleFeaturedSuffix != "" {
			compared = v.After
		}
		if compared == "" || sameText(v.Before, compared) {
			continue
		}
		op, err := nameSourceOperation(ctx, tx, v)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		v.OperationID = op
		if err = curation.QueueVerification(ctx, tx, "verify_name", IdentityDigest(e), v); err != nil {
			return err
		}
	}
	return nil
}

func (m *ModelMatcher) VerificationPlan(ctx context.Context, item curation.PendingItem) (curation.VerificationPlan, error) {
	if item.Kind != "verify_name" {
		return m.writer.VerificationPlan(ctx, item, nil)
	}
	var want curation.VerificationCandidate
	if err := json.Unmarshal(item.Evidence, &want); err != nil {
		return curation.VerificationPlan{}, err
	}
	e, err := m.evidence(ctx, m.db, item.TargetID)
	if err != nil {
		return curation.VerificationPlan{}, err
	}
	if IdentityDigest(e) != item.IdentityDigest {
		return curation.VerificationPlan{}, staleItem()
	}
	actual, err := m.currentNameCandidate(ctx, e, want)
	if err != nil {
		return curation.VerificationPlan{}, err
	}
	if actual != nil {
		if actual.Before != want.Before || (want.Structure && actual.VerificationCandidate != want) {
			return curation.VerificationPlan{}, staleItem()
		}
		actual.After = want.After
	}
	return m.writer.VerificationPlan(ctx, item, actual)
}

func (m *ModelMatcher) currentNameCandidate(ctx context.Context, e catalog.CurationEvidence, want curation.VerificationCandidate) (*curation.VerifiedName, error) {
	if e.ReleaseGroupMatchID != "" && want.TrackID == "" && want.Field == "title" && (e.ExternalID == "" || want.ExternalType == "release_group") {
		return m.currentGroupTitle(ctx, e, want)
	}
	kind, id := "release_match", e.ExternalID
	if id == "" && len(e.Tracks) == 1 && e.Tracks[0].ID == want.TrackID {
		kind, id = "recording_match", e.Tracks[0].ExternalID
	}
	if id != "" {
		match, err := m.readMatch(ctx, kind, e, id)
		if err != nil {
			if slices.Contains([]string{"track_count", "position_conflict", "media_count_mismatch"}, failureCode(err)) || errors.Is(err, sources.ErrNotFound) {
				return nil, nil
			}
			return nil, err
		}
		values, err := structuralNameValues(ctx, m.db, e, match)
		if err != nil {
			return nil, err
		}
		for _, v := range values {
			if v.Field != want.Field || v.TrackID != want.TrackID {
				continue
			}
			v.OperationID, err = nameSourceOperation(ctx, m.db, v)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			check := match.Verification
			proof := curation.VerifiedName{VerificationCandidate: v, Match: curation.NameMatchEvidence{
				LocalTracks: check.LocalTracks, ExternalTracks: check.ExternalTracks, Comparable: check.Comparable, Within: check.Within,
			}}
			if r := match.Release; r != nil {
				proof.Match.ReleaseID, proof.Match.ReleaseTitle = r.ID, r.Title
			}
			return &proof, nil
		}
	}
	return nil, nil
}

func (m *ModelMatcher) currentGroupTitle(ctx context.Context, e catalog.CurationEvidence, want curation.VerificationCandidate) (*curation.VerifiedName, error) {
	group, err := found(m.sources.ReleaseGroupDetails(ctx, "musicbrainz", e.ReleaseGroupMatchID))
	if err != nil {
		return nil, err
	}
	v := groupTitleCandidate(e, e.ReleaseGroupMatchID, group.Title)
	if v == nil || !sameText(cmp.Or(want.ExternalValue, want.After), group.Title) || !group.Complete || len(group.Editions) == 0 {
		return nil, nil
	}
	for _, edition := range group.Editions {
		title := edition.Title
		if title == "" {
			f, ok := m.sources.ReleaseFinder("musicbrainz")
			if !ok {
				return nil, sources.ErrUnavailable
			}
			detail, err := found(f.ReleaseByID(ctx, edition.ID))
			if err != nil {
				return nil, err
			}
			if detail.Group.ID != group.ID {
				return nil, nil
			}
			title = detail.Title
		}
		if looseKey(title) == "" || sameText(e.Title, title) {
			return nil, nil
		}
	}
	v.OperationID, err = nameSourceOperation(ctx, m.db, *v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &curation.VerifiedName{VerificationCandidate: *v, Match: curation.NameMatchEvidence{
		ReleaseGroupID: group.ID, ReleaseGroupTitle: group.Title, EditionCount: len(group.Editions), LocalTracks: len(e.Tracks),
	}}, nil
}

// 在领取事务外读回当前外部资料，下一轮模型及独立审查都使用刷新后的输入。
func (m *ModelMatcher) RetryStaleVerification(ctx context.Context, item curation.PendingItem) (bool, error) {
	if item.Kind == "verify_artist_credit" {
		return m.writer.HandleStaleVerification(ctx, item, "", nil)
	}
	entries, err := m.writer.LoadCurationEvidence(ctx, []string{item.TargetID})
	if err != nil {
		return false, err
	}
	e, ok := entries[item.TargetID]
	if !ok {
		return m.writer.HandleStaleVerification(ctx, item, "", nil)
	}
	var candidate *curation.VerificationCandidate
	if item.Kind == "verify_name" {
		var want curation.VerificationCandidate
		if err := json.Unmarshal(item.Evidence, &want); err != nil {
			return false, err
		}
		candidate = &want
		// 巡检建议保留原文和建议值；结构差异重新从当前发行或录音取两端的值。
		if want.Structure {
			actual, err := m.currentNameCandidate(ctx, e, want)
			if err != nil {
				return false, err
			}
			if actual != nil {
				candidate = &actual.VerificationCandidate
			} else {
				candidate = &curation.VerificationCandidate{ReleaseID: item.TargetID, TrackID: want.TrackID, Field: want.Field, Before: want.Before, After: want.After}
			}
		}
	}
	return m.writer.HandleStaleVerification(ctx, item, IdentityDigest(e), candidate)
}

func saveMatchNames(ctx context.Context, tx *sql.Tx, e catalog.CurationEvidence, m MatchResult) error {
	values := matchNameValues(e, m, true, nil)
	if len(values) == 0 {
		return nil
	}
	type name struct {
		Target     string `json:"target"`
		ID         string `json:"id"`
		SourceType string `json:"source_type"`
		External   string `json:"external"`
		Field      string `json:"field"`
		Value      string `json:"value"`
	}
	rows := make([]name, 0, len(values))
	for _, v := range values {
		sourceType, id := v.NameLinkTarget()
		target := "release"
		if v.TrackID != "" {
			target = "track"
		}
		rows = append(rows, name{target, id, sourceType, v.ExternalID, v.Field, v.After})
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO curation_match_names(release_id,target_type,target_id,field,mb_value,external_id,basis_link_id,basis_operation_id)
 SELECT $1,n.target,n.id,n.field,n.value,l.external_id,l.id,l.operation_id
 FROM jsonb_to_recordset($2::jsonb) n(target text,id uuid,source_type text,external text,field text,value text)
 JOIN external_links l ON l.source='musicbrainz' AND l.object_type=n.source_type AND l.object_id=n.id AND l.external_id=n.external AND l.operation_id IS NOT NULL
 ON CONFLICT(release_id,target_type,target_id,field,basis_link_id) DO UPDATE SET mb_value=excluded.mb_value,basis_operation_id=excluded.basis_operation_id
 WHERE (curation_match_names.mb_value,curation_match_names.basis_operation_id) IS DISTINCT FROM (excluded.mb_value,excluded.basis_operation_id)`, e.ID, jsonValue(rows))
	return err
}

// 旧库按已经对应的编号补读详情，不进入识别队列。
func (m *ModelMatcher) RefreshMatchNames(ctx context.Context, id string) error {
	e, err := m.evidence(ctx, m.db, id)
	if err != nil {
		return err
	}
	var match MatchResult
	if e.ExternalID != "" {
		match, err = m.readMatch(ctx, "release_match", e, e.ExternalID)
	} else if len(e.Tracks) == 1 && e.Tracks[0].ExternalID != "" {
		match, err = m.readMatch(ctx, "recording_match", e, e.Tracks[0].ExternalID)
	} else if e.ReleaseGroupMatchID != "" {
		g, readErr := m.sources.ReleaseGroupDetails(ctx, "musicbrainz", e.ReleaseGroupMatchID)
		err = readErr
		match = MatchResult{Status: "matched", Level: "release_group", GroupID: e.ReleaseGroupMatchID, GroupTitle: g.Title}
	} else {
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	fresh, err := m.evidence(ctx, tx, id)
	if err != nil {
		return err
	}
	if fresh.FileDigest != e.FileDigest {
		return staleItem()
	}
	if err = saveMatchNames(ctx, tx, fresh, match); err != nil {
		return err
	}
	return tx.Commit()
}

const matchNamePageSize = 8

// 每轮只处理一小页，补不了的发行跳过，在下一次巡检时重试。
// 返回最后处理过的发行和是否走完一遍。来源不可用时停在没处理的那张之前，下一轮从它继续，不算出错；
// 来源停用时一张也补不了，直接算走完，下次巡检再看。
func (w *Worker) backfillMatchNames(ctx context.Context, after string) (string, bool, error) {
	rows, err := w.db.QueryContext(ctx, `SELECT DISTINCT release_id FROM (
 SELECT l.object_id AS release_id FROM external_links l
 WHERE l.source='musicbrainz' AND l.object_type IN ('release','release_group_match') AND l.operation_id IS NOT NULL
 AND EXISTS (SELECT FROM (VALUES ('title'),('album_artist')) expected(field)
 WHERE (expected.field='title' OR l.object_type='release') AND NOT EXISTS (
 SELECT FROM curation_match_names n WHERE n.basis_link_id=l.id AND n.basis_operation_id=l.operation_id AND n.field=expected.field))
 UNION ALL SELECT m.release_id FROM external_links l JOIN tracks t ON t.id=l.object_id JOIN media m ON m.id=t.medium_id
 WHERE l.source='musicbrainz' AND l.object_type='track' AND l.operation_id IS NOT NULL
 AND EXISTS (SELECT FROM (VALUES ('title'),('artist')) expected(field) WHERE NOT EXISTS (
 SELECT FROM curation_match_names n WHERE n.basis_link_id=l.id AND n.basis_operation_id=l.operation_id AND n.field=expected.field))
 ) missing WHERE release_id>coalesce(nullif($1,'')::uuid,'00000000-0000-0000-0000-000000000000'::uuid)
 AND EXISTS (SELECT FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=missing.release_id AND t.source_status='present')
 ORDER BY release_id LIMIT $2`, after, matchNamePageSize)
	if err != nil {
		return after, false, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return after, false, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return after, false, err
	}
	for _, id := range ids {
		if err := w.ready(ctx); err != nil {
			return after, false, err
		}
		err := w.opts.RefreshMatchNames(ctx, id)
		// 同一张连着两轮都让来源不可用，而识别队列访问来源正常，就不是来源断开，跳过它。
		stuck := id == w.stalledNames && !w.policy.HasFailure("musicbrainz")
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return after, false, ctx.Err()
		case failureCode(err) == "source_disabled":
			return after, true, nil
		case curation.IsSourceUnavailable(err) && !stuck:
			w.stalledNames = id
			return after, false, nil
		case retrySnapshot(err):
			return after, false, err
		default:
			// 结构对不上、编号找不到、坏响应或输入已变化，都只影响这一张。
			w.logger.InfoContext(ctx, "匹配名补写跳过一张发行", "event", "curation.program.match_names_skipped", "module", "curation", "release_id", id, "error", err)
		}
		after = id
	}
	return after, len(ids) < matchNamePageSize, nil
}
