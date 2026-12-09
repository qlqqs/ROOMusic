package program

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

var methodNames = map[string]i18n.Text{
	"tag_id":         i18n.T("标签标识", "tag ID"),
	"barcode":        i18n.T("条码", "barcode"),
	"catalog_number": i18n.T("唱片编号", "catalog number"),
	"isrc":           i18n.T("ISRC", "ISRC"),
	"disc_id":        i18n.T("光盘目录", "disc ID"),
	"acoustid":       i18n.T("声学指纹", "audio fingerprint"),
	"search":         i18n.T("文字与曲目结构", "text and track list"),
}

func hasMarker(markers []catalog.CurationSuppression, objectType, objectID, subject, raw string) bool {
	if len(markers) == 0 {
		return false
	}
	hash := sha256.Sum256([]byte(raw))
	valueHash := hex.EncodeToString(hash[:])
	for _, marker := range markers {
		if marker.TargetType == objectType && marker.TargetID == objectID && marker.Subject == subject && marker.ValueHash == valueHash {
			return true
		}
	}
	return false
}

// 操作记录的展示字段按 UTF-8 字节限制。待定项里的外部原文另存。
func summaryText(value string) string {
	value = strings.ReplaceAll(value, "\x00", "")
	if len(value) <= 500 {
		return value
	}
	end := 500
	for !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end]
}

func summaryBasis(text i18n.Text) i18n.Text {
	return i18n.T(summaryText(text.Zh), summaryText(text.En))
}

func externalLabel(labels []sources.Label, number bool) string {
	var only string
	for _, label := range labels {
		value := strings.TrimSpace(label.Name)
		if number {
			value = strings.TrimSpace(label.CatalogNumber)
		}
		if value == "" {
			continue
		}
		if only != "" && only != value {
			return ""
		}
		only = value
	}
	if (!number && strings.EqualFold(only, "[no label]")) || (number && strings.EqualFold(only, "[none]")) {
		return ""
	}
	return only
}

func externalReleaseFields(e catalog.CurationEvidence, m sources.Release) map[string]catalog.CorrectionIntent {
	fields := map[string]catalog.CorrectionIntent{}
	add := func(name, value string) {
		value = metadata.NormalizeValue(value)
		if value != "" && len(value) <= metadata.MaxTextBytes && strings.IndexFunc(value, unicode.IsControl) < 0 {
			fields[name] = catalog.CorrectionIntent{Mode: catalog.CorrectionSet, Value: value}
		}
	}
	add("title", m.Title)
	add("album_artist", credits(m.Artists))
	add("edition", m.Disambiguation)
	add("label", externalLabel(m.Labels, false))
	add("catalog_number", externalLabel(m.Labels, true))
	add("barcode", m.Barcode)
	if len(m.Date) >= 4 {
		y, err := strconv.ParseUint(m.Date[:4], 10, 16)
		if err == nil && y > 0 {
			fields["year"] = catalog.CorrectionIntent{Mode: catalog.CorrectionSet, Value: int(y)}
		}
	}
	if types := groupAlbumTypes(m.Group); len(types) > 0 {
		fields["album_type"] = catalog.CorrectionIntent{Mode: catalog.CorrectionSet, Value: types}
	}
	for name, intent := range fields {
		// 写入口根据规范化后的意图做最终判断；已读到的标记无需打开批次。
		raw, _ := json.Marshal(intent)
		if hasMarker(e.Suppressions, "release", e.ID, name, string(raw)) {
			delete(fields, name)
		}
	}
	return fields
}

func albumTypeSource(matchOperationID string) curation.Source {
	return curation.Source{MatchOperationID: matchOperationID, Kind: "source", Provider: "musicbrainz", WriterLevel: catalog.LevelProgramExternal, BasisText: i18n.T("MusicBrainz 发行组类型", "MusicBrainz release group type")}
}

func groupAlbumTypes(g sources.Group) []string {
	types, _ := catalog.NormalizeAlbumTypes(append([]string{g.PrimaryType}, g.SecondaryTypes...))
	return types
}

func groupFields(e catalog.CurationEvidence, m MatchResult) map[string]catalog.CorrectionIntent {
	r := sources.Release{Date: m.GroupFirstReleaseDate, Group: sources.Group{PrimaryType: m.GroupPrimaryType, SecondaryTypes: m.GroupSecondaryTypes}}
	if m.Rule != "partial_subset" && m.Rule != "partial_superset" {
		r.Title, r.Artists = m.GroupTitle, m.Credits
	}
	return externalReleaseFields(e, r)
}

type groupPlan struct {
	result, joinID string
	link           bool
}

func planGroup(ctx context.Context, db operations.Queryer, e catalog.CurationEvidence, externalID string) (groupPlan, error) {
	if externalID == "" {
		return groupPlan{}, nil
	}
	if e.GroupChangeSource != "" && e.GroupChangeSource != "curation" {
		return groupPlan{result: "manual"}, nil
	}
	groups, err := curation.ObjectsLinkedTo(ctx, db, "musicbrainz", "release_group", externalID)
	if err != nil {
		return groupPlan{}, err
	}
	if slices.Contains(groups, e.GroupID) {
		return groupPlan{result: "linked"}, nil
	}
	visible, err := catalog.VisibleCurationGroups(ctx, db, groups)
	if err != nil {
		return groupPlan{}, err
	}
	switch len(visible) {
	case 1:
		if hasMarker(e.Suppressions, "release", e.ID, "group_join", visible[0]) {
			return groupPlan{result: "suppressed"}, nil
		}
		return groupPlan{joinID: visible[0]}, nil
	case 0:
		// 这一页前面的发行可能刚把本组对应到了另一个外部专辑。
		links, err := curation.LinksOf(ctx, db, "release_group", []string{e.GroupID})
		if err != nil {
			return groupPlan{}, err
		}
		for _, link := range links {
			if link.Source == "musicbrainz" {
				return groupPlan{result: "conflict"}, nil
			}
		}
		agree, err := catalog.CurationGroupMembersAgree(ctx, db, e.GroupID, e.ID, externalID)
		if err != nil {
			return groupPlan{}, err
		}
		if agree {
			if hasMarker(e.Suppressions, "release_group", e.GroupID, "external_link", "musicbrainz\x00"+externalID) {
				return groupPlan{result: "suppressed"}, nil
			}
			return groupPlan{link: true}, nil
		}
	}
	return groupPlan{result: "conflict"}, nil
}

func linkNeeded(e catalog.CurationEvidence, links []curation.LinkIntent) bool {
	linkedTracks := make(map[string]string, len(e.Tracks))
	for _, track := range e.Tracks {
		linkedTracks[track.ID] = track.ExternalID
	}
	for _, link := range links {
		var occupied bool
		switch link.ObjectType {
		case "release":
			occupied = e.ExternalID != ""
		case "release_group_match":
			occupied = e.ReleaseGroupMatchID != ""
		case "track":
			occupied = linkedTracks[link.ObjectID] != ""
		case "release_group":
			// planGroup 已经核对了本组的最新对应。
			return true
		}
		if !occupied && !hasMarker(e.Suppressions, link.ObjectType, link.ObjectID, "external_link", "musicbrainz\x00"+link.ExternalID) {
			return true
		}
	}
	return false
}

var errArtistCreditUnconfirmed = errors.New("共同艺人署名未能对位")

func (w *Worker) applyMatch(ctx context.Context, u *unit, e catalog.CurationEvidence, m MatchResult, out *outcome) (group, artistStatus string, proposals []curation.ArtistCreditProposal, err error) {
	p, err := planMatch(ctx, w.db, e, m)
	if err != nil {
		return "", "", nil, err
	}
	p.links.RequireAll = m.Level == "artist" || u.judge != nil
	if c := u.judge; c != nil {
		p.links.Source = curation.Source{Kind: "model", Provider: curation.NormalizeProvider(c.Model), WriterLevel: catalog.LevelModelExternal, Basis: m.Rule}
		p.links.ConversationID = c.Conversation
		p.links.CheckEvidence = func(ctx context.Context, tx *sql.Tx) error {
			var valid bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_work_states WHERE subject='release' AND target_id=$1 AND generation=$2 AND result->'judge'->>'item_id'=$3 AND file_digest=curation_release_file_digest(target_id) AND EXISTS(SELECT FROM curation_eligible_releases WHERE id=target_id) FOR SHARE)`, e.ID, c.Generation, c.ItemID).Scan(&valid)
			if err == nil && !valid {
				return errReleaseChanged
			}
			return err
		}
	} else if !u.programOnly || u.fullRequery {
		// 查询出站后可能刚被人工确认不对应，在对应写锁内复核。
		p.links.CheckEvidence = func(ctx context.Context, tx *sql.Tx) error {
			var stale bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_active_match_dismissals WHERE release_id=$1)
 OR ($2 AND NOT EXISTS (SELECT FROM curation_work_states WHERE subject='release' AND target_id=$1
 AND generation=$3 AND (redo_requested_at=$5 OR updated_at=$4 AND `+canceledQueryRequestSQL+`)))`, e.ID, u.fullRequery, u.releaseState.Generation, u.releaseState.UpdatedAt, u.releaseState.RedoRequestedAt).Scan(&stale)
			if err == nil && stale {
				return errReleaseChanged
			}
			return err
		}
	}
	local, err := catalog.LoadCurationArtistCredits(ctx, w.db, e.ID)
	switch {
	case err == nil:
		p.splits, _ = planCreditSplits(local, e, m)
		p.artists, proposals, err = w.identifyArtists(ctx, local, e, m, u.offline || u.judge != nil)
		if err != nil {
			return "", "", nil, err
		}
		if u.programOnly && u.judge == nil {
			proposals = nil
		}
		if m.Level == "artist" && (len(p.artists) == 0 || len(p.artists) != len(m.Credits)) {
			return "", "", nil, errArtistCreditUnconfirmed
		}
		artistStatus = "done"
	case !errors.Is(err, catalog.ErrArtistCatalogPreparing):
		return "", "", nil, err
	case m.Level == "artist":
		return "", "", nil, errArtistCreditUnconfirmed
	}
	out.trackRequests, out.releaseFields, out.snapshotID = p.tracks, p.fields, p.snapshotID
	err = u.writeFields(ctx, func(ctx context.Context, writer *curation.Writer, step matchStep) error {
		group, err = writeMatch(ctx, writer, p, step, nil)
		return err
	})
	if m.Level == "artist" && (failureCode(err) == "occupied" || failureCode(err) == "suppressed") {
		return "", "", nil, errArtistCreditUnconfirmed
	}
	return group, artistStatus, proposals, err
}

// 只承认计划认定的艺人和发行组对应，以及由该次写入产生的归组。
func afterGroupMatch(before, after catalog.CurationEvidence, out outcome) catalog.CurationEvidence {
	m := out.match
	artists := m.Credits
	if m.Release != nil {
		artists = m.Release.Artists
	}
	if m.Recording != nil {
		artists = m.Recording.Artists
	}
	if len(artists) == 1 && after.ArtistMBID == artists[0].ArtistID && out.artistLinks == "done" {
		before.ArtistMBID = after.ArtistMBID
	}
	if m.Level != "release_group" || m.GroupID == "" {
		return before
	}
	before = afterMatchFields(before, after, groupFields(before, m))
	if after.ReleaseGroupMatchID == m.GroupID {
		before.ReleaseGroupMatchID = after.ReleaseGroupMatchID
		before.ExternalGroupID = after.ExternalGroupID
	}
	if out.group == "joined" && after.GroupChangeSource == "curation" && after.GroupExternalID == m.GroupID {
		before.GroupID, before.GroupChangeSource = after.GroupID, after.GroupChangeSource
	}
	if (out.group == "joined" || out.group == "linked") && after.GroupExternalID == m.GroupID {
		before.GroupExternalID = after.GroupExternalID
	}
	return before
}

type matchWritePlan struct {
	snapshotFetchedAt time.Time
	snapshotID        string
	splits            []curation.CreditSplit
	albumCredit       *curation.ReleaseArtistCredit
	trackTitleSource  string
	artists           []curation.LinkIntent
	tracks            []curation.TrackRequest
	evidence          catalog.CurationEvidence
	group             groupPlan
	links             curation.LinkRequest
	fields            map[string]catalog.CorrectionIntent
}

func groupMatchLinks(e catalog.CurationEvidence, m MatchResult) curation.LinkRequest {
	return curation.LinkRequest{
		ReleaseID: e.ID, ExternalSource: "musicbrainz", Method: m.Method, Confidence: "certain",
		External: curation.ExternalSummary{Title: summaryText(m.GroupTitle), Artist: summaryText(credits(m.Credits)), DiscCount: len(e.DiscPositions()), TrackCount: len(e.Tracks)},
		Links:    []curation.LinkIntent{{ObjectType: "release_group_match", ObjectID: e.ID, ExternalID: m.GroupID}},
	}
}

func planMatch(ctx context.Context, db operations.Queryer, e catalog.CurationEvidence, m MatchResult) (matchWritePlan, error) {
	var plan groupPlan
	request := curation.LinkRequest{ExternalSource: "musicbrainz"}
	var fields map[string]catalog.CorrectionIntent
	request.ReleaseID, request.Method, request.Confidence = e.ID, m.Method, "certain"
	var basis i18n.Text
	method := methodNames[m.Method]
	groupID := m.GroupID
	if m.Release != nil {
		groupID = m.Release.Group.ID
	}
	if groupID != "" {
		var err error
		plan, err = planGroup(ctx, db, e, groupID)
		if err != nil {
			return matchWritePlan{}, err
		}
	}
	if r := m.Release; r != nil {
		request.External = curation.ExternalSummary{Title: summaryText(r.Title), Artist: summaryText(credits(r.Artists)), Label: summaryText(externalLabel(r.Labels, false)), Date: summaryText(r.Date), Country: summaryText(r.Country)}
		request.External.DiscCount = len(r.Media)
		for _, disc := range r.Media {
			count := max(disc.TrackCount, len(disc.Tracks))
			if count == 0 {
				request.External.TrackCount = 0
				break
			}
			request.External.TrackCount += count
		}
		basis = i18n.T(fmt.Sprintf("MusicBrainz 发行 %s，依据%s", r.ID, method.Zh), fmt.Sprintf("MusicBrainz release %s, matched by %s", r.ID, method.En))
		request.Links = append(request.Links, curation.LinkIntent{ObjectType: "release", ObjectID: e.ID, ExternalID: r.ID, ExternalGroupID: r.Group.ID})
	} else if m.Level == "release_group" {
		fields = groupFields(e, m)
		request = groupMatchLinks(e, m)
		basis = i18n.T(fmt.Sprintf("MusicBrainz 发行组 %s，依据%s", m.GroupID, method.Zh), fmt.Sprintf("MusicBrainz release group %s, matched by %s", m.GroupID, method.En))
	} else if m.Level == "artist" {
		request.External = curation.ExternalSummary{Artist: summaryText(credits(m.Credits))}
		basis = i18n.T("MusicBrainz 录音候选的共同署名", "Shared artist credit across MusicBrainz recording candidates")
	} else {
		r := m.Recording
		request.External = curation.ExternalSummary{Title: summaryText(r.Title), Artist: summaryText(credits(r.Artists))}
		basis = i18n.T(fmt.Sprintf("MusicBrainz 录音 %s，依据%s", r.ID, method.Zh), fmt.Sprintf("MusicBrainz recording %s, matched by %s", r.ID, method.En))
	}
	if plan.link {
		request.Links = append(request.Links, curation.LinkIntent{ObjectType: "release_group", ObjectID: e.GroupID, ExternalID: groupID})
	}
	request.External.LocalDiscCount, request.External.LocalTrackCount = len(e.DiscPositions()), len(e.Tracks)
	request.Source = curation.Source{WriterLevel: catalog.LevelProgramExternal, Kind: "source", Provider: "musicbrainz", BasisText: basis}
	for _, pair := range m.Pairs {
		if pair.RecordingID != "" {
			request.Links = append(request.Links, curation.LinkIntent{ObjectType: "track", ObjectID: pair.TrackID, ExternalID: pair.RecordingID})
		}
	}
	p := matchWritePlan{evidence: e, group: plan, links: request, fields: fields}
	if m.Release != nil {
		err := p.planSnapshot(ctx, db, m)
		return p, err
	}
	if m.canFillTrackFields() {
		p.tracks = planTrackFields(e, m)
		p.trackTitleSource = m.RepresentativeID
	}
	return p, nil
}

type matchStep func(context.Context, string, func(batch, key string) error) error

func writeMatch(ctx context.Context, writer *curation.Writer, p matchWritePlan, write matchStep, opIDs *[]string) (string, error) {
	var group string
	err := writer.MatchWrite(ctx, operations.Origin{}, "", func(tx *sql.Tx, scoped *curation.Writer) error {
		var err error
		group, err = applyMatchPlan(ctx, tx, scoped, p, write, opIDs)
		return err
	})
	return group, err
}

func applyMatchPlan(ctx context.Context, db *sql.Tx, writer *curation.Writer, p matchWritePlan, write matchStep, opIDs *[]string) (string, error) {
	e, plan, request := p.evidence, p.group, p.links
	record := func(id string) {
		if opIDs != nil && id != "" {
			*opIDs = append(*opIDs, id)
		}
	}
	var applied curation.LinkApplied
	if linkNeeded(e, request.Links) {
		err := write(ctx, "links", func(batch, key string) error {
			request.BatchID, request.Key = batch, key
			var err error
			applied, err = writer.ApplyLinks(ctx, request)
			record(applied.OperationID)
			return err
		})
		if err != nil {
			return "", err
		}
	}
	if plan.link {
		switch applied.Skipped["release_group:"+e.GroupID] {
		case "suppressed":
			plan.result = "suppressed"
		case "occupied":
			plan.result = "conflict"
		default:
			plan.result = "linked"
		}
	}
	// 只关联本次自动对应派生的操作。重试时依据当前对应的所有者恢复关联。
	isEditionMatch := len(request.Links) > 0 && (request.Links[0].ObjectType == "release" || request.Links[0].ObjectType == "release_group_match")
	if p.snapshotID != "" {
		owner, err := releaseMatchOwner(ctx, db, e.ID, request.Links[0].ExternalID)
		if err != nil {
			return "", err
		}
		request.Source.MatchOperationID = owner
	} else if isEditionMatch && request.ConfirmedBy == "" {
		link := request.Links[0]
		if slices.Contains(applied.Written, link) {
			request.Source.MatchOperationID = applied.OperationID
		} else {
			err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT l.operation_id::text FROM external_links l JOIN operations o ON o.id=l.operation_id
    WHERE l.source='musicbrainz' AND l.object_type=$1 AND l.object_id=$2 AND l.external_id=$3 AND o.origin->>'source'='curation' AND NOT o.origin ? 'confirmed_by'),'')`, link.ObjectType, link.ObjectID, link.ExternalID).Scan(&request.Source.MatchOperationID)
			if err != nil {
				return "", err
			}
		}
	}
	artistRequest := request
	if len(p.artists)+len(p.splits) > 0 && request.Source.Kind == "model" {
		artistRequest.Source = curation.Source{MatchOperationID: request.Source.MatchOperationID, Kind: "source", Provider: "musicbrainz", WriterLevel: catalog.LevelProgramExternal, BasisText: i18n.T("MusicBrainz 发行的艺人署名", "Artist credits from the MusicBrainz release")}
	}
	if err := writeCreditSplits(ctx, writer, artistRequest, p.splits, write); err != nil {
		return "", err
	}
	if err := writeArtistLinks(ctx, db, writer, artistRequest, p.artists, p.splits, write); err != nil {
		return "", err
	}
	if err := writeMatchFields(ctx, writer, p, request, write, record); err != nil {
		return "", err
	}
	return writeMatchGroup(ctx, writer, e, plan, request, write, record)
}

func writeMatchFields(ctx context.Context, writer *curation.Writer, p matchWritePlan, request curation.LinkRequest, write matchStep, record func(string)) error {
	if len(p.fields) == 0 && len(p.tracks) == 0 {
		return nil
	}
	return writer.MatchFields(ctx, func(ctx context.Context, writer *curation.Writer) error {
		return applyMatchFields(ctx, writer, p, request, write, record)
	})
}

func applyMatchFields(ctx context.Context, writer *curation.Writer, p matchWritePlan, request curation.LinkRequest, write matchStep, record func(string)) error {
	if p.snapshotID != "" {
		return writeSnapshotFields(ctx, writer, p, request, write, record)
	}
	e := p.evidence
	editionFields := map[string]catalog.CorrectionIntent{}
	basicFields := map[string]catalog.CorrectionIntent{}
	var typeFields map[string]catalog.CorrectionIntent
	for name, value := range p.fields {
		switch name {
		case "album_type":
			typeFields = map[string]catalog.CorrectionIntent{name: value}
		case "edition", "label", "barcode", "catalog_number":
			editionFields[name] = value
		default:
			basicFields[name] = value
		}
	}
	applyFields := func(step string, fields map[string]catalog.CorrectionIntent, source curation.Source, credit *curation.ReleaseArtistCredit) error {
		if len(fields) == 0 {
			return nil
		}
		return write(ctx, step, func(batch, key string) error {
			result, err := writer.Apply(ctx, curation.Request{ArtistCredit: credit, ExpectedScan: e.FieldInputs, ConfirmedBy: request.ConfirmedBy, ConversationID: request.ConversationID, ReleaseID: e.ID, Fields: fields, Source: source, BatchID: batch, Key: key})
			record(result.OperationID)
			return err
		})
	}
	basicStep := "fields"
	if len(request.Links) > 0 && request.Links[0].ObjectType == "release" {
		basicStep = "basic_fields"
	}
	if err := applyFields(basicStep, basicFields, request.Source, p.albumCredit); err != nil {
		return err
	}
	if err := applyFields("edition_fields", editionFields, request.Source, nil); err != nil {
		return err
	}
	if err := applyFields("album_type", typeFields, albumTypeSource(request.Source.MatchOperationID), nil); err != nil {
		return err
	}
	trackOrigin := request
	if p.trackTitleSource != "" {
		basis := trackOrigin.Source.BasisText
		if basis.Zh == "" {
			basis = i18n.T(trackOrigin.Source.Basis, trackOrigin.Source.Basis)
		}
		trackOrigin.Source.BasisText = i18n.T(basis.Zh+"，曲名取自发行 "+p.trackTitleSource, basis.In(i18n.En)+", track title from release "+p.trackTitleSource)
	}
	if err := writeTrackFields(ctx, writer, p.tracks, trackOrigin, write, record); err != nil {
		return err
	}
	return nil
}

func writeMatchGroup(ctx context.Context, writer *curation.Writer, e catalog.CurationEvidence, plan groupPlan, request curation.LinkRequest, write matchStep, record func(string)) (string, error) {
	if plan.joinID == "" {
		return plan.result, nil
	}
	group := "joined"
	err := write(ctx, "group", func(batch, key string) error {
		result, err := writer.JoinGroup(ctx, curation.JoinRequest{ExternalSource: request.ExternalSource, ConfirmedBy: request.ConfirmedBy, ConversationID: request.ConversationID, ReleaseID: e.ID, GroupID: plan.joinID, Source: request.Source, BatchID: batch, Key: key})
		record(result.OperationID)
		var failure *operations.Failure
		if errors.As(err, &failure) && failure.Code == "nothing_to_apply" {
			group = "suppressed"
		}
		return err
	})
	var failure *operations.Failure
	if errors.As(err, &failure) {
		switch failure.Code {
		case "manual_structure":
			return "manual", nil
		case "same_group":
			return "linked", nil
		case "no_strong_evidence", "group_not_found":
			return "conflict", nil
		}
	}
	return group, err
}

func (w *Worker) finishEditionMerge(ctx context.Context, u *unit, edition sources.Release) error {
	action, err := w.writer.ProgramMergePreview(ctx, edition)
	if err != nil {
		return err
	}
	if action != nil && action.JoinRelease != "" {
		source := curation.Source{WriterLevel: catalog.LevelProgramExternal, Kind: "source", Provider: "musicbrainz", BasisText: i18n.T("同版发行含相同录音，保留两份并归入同组", "Both copies of this edition contain the same recordings and were kept in the same group.")}
		err = u.writeInBatch(ctx, "duplicate_group/"+action.JoinRelease+"/"+action.JoinGroup, func(batch, key string) error {
			_, err := w.writer.JoinGroup(ctx, curation.JoinRequest{ReleaseID: action.JoinRelease, GroupID: action.JoinGroup, ExternalSource: "musicbrainz", Source: source, BatchID: batch, Key: key})
			return err
		})
		switch failureCode(err) {
		case "manual_structure", "same_group", "no_strong_evidence", "group_not_found":
		default:
			if err != nil {
				return err
			}
		}
	}
	if action != nil && action.Merge != nil {
		preview := action.Merge
		source := curation.Source{WriterLevel: catalog.LevelProgramExternal, Kind: "source", Provider: "musicbrainz", BasisText: i18n.T("两个发行的整碟录音对应完整覆盖同一 MusicBrainz 版本", "The recordings on both releases cover the same MusicBrainz edition in full.")}
		err = u.writeInBatch(ctx, "release_merge/"+preview.Target.ID+"/"+preview.Source.ID, func(batch, key string) error {
			return w.writer.MergeProgramEdition(ctx, edition, *preview, source, batch, key)
		})
		if err != nil {
			return err
		}
	}
	return w.writer.DiscoverReleaseMerges(ctx, edition.ID, resourceRuleVersion)
}
