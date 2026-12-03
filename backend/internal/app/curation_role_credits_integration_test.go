package app

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const modelComposerQuote = "合成甲 & 合成乙 and 合成丙"
const programComposerNames = "合成甲 | 合成乙 and 合成丙"
const modelComposerNames = "合成甲 & 合成乙 | 合成丙"

type composerReply struct {
	quote      string
	occurrence int
	parts      []string
	join       string
}

func seedComposerCredit(t *testing.T, f *curationFixture, track, raw string, occurrence int) {
	t.Helper()
	mustExec(t, f.application, `INSERT INTO track_credits(track_id,role,name,position) VALUES($1,'composer',$2,$3)`, track, raw, occurrence+1)
	mustExec(t, f.application, `INSERT INTO artist_tag_evidence(track_id,role,tag_key,occurrence_index,raw_value,source_kind)
 VALUES($1,'composer','COMPOSER',$2,$3,'tag')`, track, occurrence, raw)
}

func refreshCorrectionArtists(t *testing.T, f *curationFixture, release string) {
	t.Helper()
	tx, err := f.application.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, governance.LockCatalogWrites(t.Context(), tx))
	requireCurationOK(t, catalog.RefreshMatchCredits(t.Context(), tx, release))
	requireCurationOK(t, tx.Commit())
}

func assertComposerNames(t *testing.T, f *curationFixture, track, want string) {
	t.Helper()
	got := programString(t, f.application, `SELECT coalesce(string_agg(n.spelling,' | ' ORDER BY c.position,n.spelling),'')
 FROM artist_effective_credits c JOIN artist_names n ON n.id=c.name_id WHERE c.track_id=$1 AND c.role='composer'`, track)
	if got != want {
		t.Errorf("有效作曲署名 = %q，期望 %q", got, want)
	}
}

func bindComposerReplies(t *testing.T, item curation.FillItem, replies ...composerReply) []curation.FillCheck {
	t.Helper()
	rows := []fillRow{newFillRow(item, 1)}
	fields := make([]map[string]any, 0, len(replies))
	for _, reply := range replies {
		fields = append(fields, map[string]any{
			"target": "f1", "field": "composer", "parts": reply.parts, "joins": []string{reply.join},
			"source": map[string]any{"file_id": "f1", "tag": "COMPOSER", "occurrence_index": reply.occurrence, "quote": reply.quote},
		})
	}
	var cells []string
	for i, role := range item.Releases[0].Files[0].RoleCredits {
		for _, r := range replies {
			if role.Role == "composer" && role.OccurrenceIndex == r.occurrence {
				cells = append(cells, "f1.role_credits."+strconv.Itoa(i))
			}
		}
	}
	raw, err := json.Marshal(map[string]any{"item_id": "i1", "digest": item.Digest, "fields": fields, "status": fillTestStatus(rows[0].modelInput, cells...)})
	requireCurationOK(t, err)
	bindFillAnswers(rows, []json.RawMessage{raw})
	if row := rows[0]; row.Error != "" || len(row.Checks) != len(replies) {
		t.Fatalf("模型回包解析结果：错误 %q，核对项 %+v", row.Error, row.Checks)
	}
	return rows[0].Checks
}

func applyModelComposerSplit(t *testing.T, f *curationFixture, batch, release, track string) {
	t.Helper()
	seedComposerCredit(t, f, track, modelComposerQuote, 0)
	refreshCorrectionArtists(t, f, release)
	assertComposerNames(t, f, track, programComposerNames)
	projectCorrections(t, f.application, release)
	run, item := claimCorrection(t, f.writer)
	reply := composerReply{quote: modelComposerQuote, parts: []string{"合成甲 & 合成乙", "合成丙"}, join: " and "}
	checks := bindComposerReplies(t, item, reply)
	if !checks[0].Accepted || !checks[0].Different {
		t.Fatalf("合法模型分段应通过出处核对：%+v", checks[0])
	}
	requireCurationOK(t, f.writer.CompleteCorrection(t.Context(), run, batch, f.admin.id, "mock-model", item, checks))
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM local_credit_parts p
 JOIN curation_correction_values v ON (v.operation_id,v.track_id,v.field)=(p.operation_id,p.target_id,p.role)
 WHERE p.target_id=$1 AND p.role='composer' AND p.source_ref=p.target_id::text||'/COMPOSER/0' AND p.raw=$2
 AND p.parts='["合成甲 & 合成乙","合成丙"]' AND p.joins='[" and "]' AND v.before_value=$2 AND v.value='合成甲 & 合成乙 / 合成丙'`, track, modelComposerQuote)
	assertComposerNames(t, f, track, modelComposerNames)
}

func TestPostgreSQLModelSplitRoleCreditRefs(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "合成署名目录", "模型拆分署名")
	applyModelComposerSplit(t, f, f.batch(t, "model"), release, track)
	mustExec(t, f.application, `UPDATE catalog_projection_state SET status='ready',manifest_sealed=true,published_generation=target_generation,
 published_textnorm_version=textnorm_version,published_search_projection_version=search_projection_version WHERE capability='artists'`)

	media, err := catalog.NewStore(f.application.database).LoadReleaseMedia(t.Context(), release)
	requireCurationOK(t, err)
	if len(media) != 1 || len(media[0].Tracks) != 1 || media[0].Tracks[0].ID != track || len(media[0].Tracks[0].Credits) != 1 {
		t.Fatalf("曲目及角色署名结构不符：%+v", media)
	}
	credit := media[0].Tracks[0].Credits[0]
	if credit.Role != "composer" || credit.Name != modelComposerQuote || len(credit.ArtistRefs) != 2 {
		t.Fatalf("模型拆分后的作曲署名 = %+v，期望保留原文 %q 和两个艺人引用", credit, modelComposerQuote)
	}
	for i, name := range []string{"合成甲 & 合成乙", "合成丙"} {
		wantID := programString(t, f.application, `SELECT c.artist_id::text
 FROM artist_effective_credits c JOIN artist_names n ON n.id=c.name_id
 WHERE c.track_id=$1 AND c.role='composer' AND n.spelling=$2`, track, name)
		ref := credit.ArtistRefs[i]
		if ref.Name != name || ref.ArtistID != wantID {
			t.Errorf("第 %d 个引用 = %+v，期望姓名 %q、身份 %s", i+1, ref, name, wantID)
		}
	}
}

func TestPostgreSQLCorrectionRoleCreditModelSplitAndBatchRevert(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	batch := f.batch(t, "model")
	var tracks []string
	for _, title := range []string{"合成角色专辑甲", "合成角色专辑乙"} {
		release, track := seedCorrectionRelease(t, f.application, f.rootID, title, title)
		applyModelComposerSplit(t, f, batch, release, track)
		tracks = append(tracks, track)
	}
	requireCurationOK(t, f.writer.CloseBatch(t.Context(), batch))
	reverted := f.scope(t, curation.Scope{Kind: "batch", ID: batch}, "", uuid.New(), uuid.New())
	if reverted.Reverted != len(tracks) || len(reverted.Skipped) != 0 || reverted.NextCursor != nil {
		t.Fatalf("整批撤销结果 = %+v，期望撤销 %d 条", reverted, len(tracks))
	}
	for _, track := range tracks {
		assertComposerNames(t, f, track, programComposerNames)
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_values WHERE track_id=$1 AND field='composer' AND withdrawn_by IS NOT NULL`, track)
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_suppressions WHERE target_type='track' AND target_id=$1 AND subject='credit_parts_composer'`, track)
	}
}

func TestPostgreSQLCorrectionRoleCreditKeepsInvalidSplitsForReview(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "合成拒绝目录", "合成拒绝专辑")
	replies := []composerReply{
		{quote: "合成甲 & 合成乙附字", occurrence: 0, parts: []string{"合成甲", "合成乙"}, join: " & "},
		{quote: "合成丙，合成丁", occurrence: 1, parts: []string{"合成丙", "不存在的姓名"}, join: "，"},
		{quote: "合成戊&合成己", occurrence: 2, parts: []string{"合成戊", "合成己"}, join: "&"},
	}
	for _, reply := range replies {
		seedComposerCredit(t, f, track, reply.quote, reply.occurrence)
	}
	projectCorrections(t, f.application, release)
	run, item := claimCorrection(t, f.writer)
	checks := bindComposerReplies(t, item, replies...)
	requireCurationOK(t, f.writer.CompleteCorrection(t.Context(), run, f.batch(t, "model"), f.admin.id, "mock-model", item, checks))

	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM local_credit_parts WHERE target_id=$1`, track)
	b3RequireCount(t, f.application, len(replies), `SELECT count(*) FROM curation_correction_values WHERE track_id=$1 AND unverified AND field='composer'`, track)
	raw := programString(t, f.application, `SELECT result::text FROM curation_correction_scopes WHERE directory_key=$1 AND status='done'`, item.ID)
	var recorded []curation.FillCheck
	requireCurationOK(t, json.Unmarshal([]byte(raw), &recorded))
	if len(recorded) != len(replies) {
		t.Fatalf("应逐条记录 %d 条拒绝，实际 %+v", len(replies), recorded)
	}
	for i, c := range recorded {
		if c.Accepted || c.Different || !c.Unverified || c.Reason != "split_mismatch" || c.Source.Quote != replies[i].quote {
			t.Errorf("第 %d 条应记录原出处及 split_mismatch，并标待核实，实际 %+v", i+1, c)
		}
	}
}

func TestPostgreSQLCorrectionRoleCreditInvalidatesStaleModelParts(t *testing.T) {
	for _, name := range []string{"文本变化", "标签次序变化", "范围出处变化"} {
		t.Run(name, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			release, track := seedCorrectionRelease(t, f.application, f.rootID, "合成出处目录", "合成出处专辑")
			applyModelComposerSplit(t, f, f.batch(t, "model"), release, track)
			want := programComposerNames
			switch name {
			case "文本变化":
				const replacement = "合成新甲，合成新乙"
				mustExec(t, f.application, `UPDATE artist_tag_evidence SET raw_value=$2 WHERE track_id=$1 AND role='composer'`, track, replacement)
				mustExec(t, f.application, `UPDATE track_credits SET name=$2 WHERE track_id=$1 AND role='composer'`, track, replacement)
				want = "合成新甲 | 合成新乙"
				refreshCorrectionArtists(t, f, release)
			case "标签次序变化":
				mustExec(t, f.application, `UPDATE artist_tag_evidence SET occurrence_index=1 WHERE track_id=$1 AND role='composer'`, track)
				refreshCorrectionArtists(t, f, release)
			case "范围出处变化":
				mustExec(t, f.application, `UPDATE tracks SET relative_path='合成出处目录/改名.flac' WHERE id=$1`, track)
				projectCorrections(t, f.application, release)
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids=ARRAY[$1::uuid] AND status='waiting' AND operation_id IS NULL`, release)
			}
			assertComposerNames(t, f, track, want)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM local_credit_parts WHERE target_id=$1 AND role='composer' AND raw=$2`, track, modelComposerQuote)
		})
	}
}
