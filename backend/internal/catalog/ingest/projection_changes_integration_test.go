package ingest

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func TestPostgreSQLScanProjectionMixedInputs(t *testing.T) {
	f := newProjectionFixture(t)
	type change struct {
		name                    string
		fields, artists, search bool
		edit                    func(*SourceObservation)
	}
	cases := []change{
		{"原样", false, false, false, func(*SourceObservation) {}},
		{"作品", true, false, true, func(o *SourceObservation) { o.Title = "New Song"; o.Work = "Suite BWV 1010" }},
		{"艺人观察", true, true, false, func(o *SourceObservation) { o.FieldSources = map[string]string{"artist": "id3v2"} }},
		{"艺人标签原文", false, true, false, func(o *SourceObservation) { o.ArtistTagEvidence[0].RawValue = "New Composer" }},
		{"艺人标签来源", false, false, false, func(o *SourceObservation) { o.ArtistTagEvidence[0].SourceKind = "id3v2" }},
		{"文件音频", false, false, false, func(o *SourceObservation) {
			o.FileIDs = map[string][]string{"ARCHIVE_ID": {"Second"}}
			o.SampleRate = 96000
			o.BitDepth = 24
		}},
		{"ISRC", true, false, false, func(o *SourceObservation) { o.Identifiers[0].Value = "USABC2000002" }},
		{"其他编号", false, false, false, func(o *SourceObservation) { o.Identifiers[1].Value = "12345678-0000-4000-8000-000000000002" }},
		{"署名位置", true, true, true, func(*SourceObservation) {}},
		{"署名来源", false, true, false, func(o *SourceObservation) { o.Credits[0].Source = "lyrics" }},
		{"署名细分", false, false, false, func(o *SourceObservation) { o.Credits[1].Detail = "Violin" }},
	}
	var albums []*projectionAlbum
	for _, tc := range cases {
		a := newProjectionAlbum(tc.name, 2)
		o := &a.observations[0]
		switch tc.name {
		case "作品":
			o.Work = "Suite BWV 1009"
		case "艺人标签原文", "艺人标签来源":
			o.ArtistTagEvidence = []metadata.ArtistTagEvidence{{Role: "composer", TagKey: "COMPOSER", RawValue: "Composer", SourceKind: "flac"}}
		case "文件音频":
			o.FileIDs = map[string][]string{"ARCHIVE_ID": {"First"}}
			o.SampleRate = 48000
			o.BitDepth = 16
		case "ISRC", "其他编号":
			o.Identifiers = []metadata.Identifier{{Kind: "isrc", Value: "USABC2000001"}, {Kind: "mb_artist", Value: "12345678-0000-4000-8000-000000000001"}}
		case "署名位置", "署名来源", "署名细分":
			o.Credits = []metadata.Credit{{Role: "performer", Name: "Ada", Source: "tag"}, {Role: "performer", Name: "Zoe", Source: "tag"}}
		}
		albums = append(albums, a)
	}
	f.scan(albums...)
	// 先发布一份顺序相反的旧署名，重扫只更改 position。
	for i, tc := range cases {
		if tc.name == "署名位置" {
			feedbackExec(t, f.db, `UPDATE track_credits SET position=3-position WHERE track_id=$1`, albums[i].tracks[0])
		}
	}
	f.publishSetup()
	before := f.stamps()
	live := searchFeedbackState(t, f.db).LiveUpdated
	for i, tc := range cases {
		tc.edit(&albums[i].observations[0])
	}
	newAlbum := newProjectionAlbum("新增", 1)
	f.scan(append(albums, newAlbum)...)
	after := f.stamps()
	for i, tc := range cases {
		a := albums[i]
		for _, id := range []string{a.id, a.tracks[0], a.tracks[1]} {
			old, now := before[id], after[id]
			// 只有首曲的来源变了，发行和另一首的字段行原样保留。
			rewrite, publish := tc.fields && id == a.tracks[0], tc.search && id == a.tracks[0]
			step := 0
			if publish {
				step = 1
			}
			if (old.fieldRows != now.fieldRows) != rewrite || (old.artistRows != now.artistRows) != tc.artists ||
				(old.searchIDs != now.searchIDs) != publish || now.revision != old.revision+step {
				t.Errorf("%s %s：字段改写 %t，艺人改写 %t，搜索改写 %t，revision 增量 %d", tc.name, id, old.fieldRows != now.fieldRows, old.artistRows != now.artistRows, old.searchIDs != now.searchIDs, now.revision-old.revision)
			}
		}
	}
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM catalog_search_values WHERE field='work_catalog' AND original_value='BWV 1010'`, "1")
	if got := searchFeedbackState(t, f.db).LiveUpdated - live; got != 4 {
		t.Errorf("混合批 live_updated 增量 %d，期望 4", got)
	}
	for _, id := range []string{newAlbum.id, newAlbum.tracks[0]} {
		if s := after[id]; s.revision != 1 || s.searchIDs == "" || s.fieldRows == "" || s.artistRows == "" {
			t.Errorf("新对象未完整发布 %s", id)
		}
	}
	albums = append(albums, newAlbum)
	live = searchFeedbackState(t, f.db).LiveUpdated
	observed := projectionStrings(t, f.db, `SELECT min(observed_at)::text FROM tracks`)
	f.scan(albums...)
	if !maps.Equal(after, f.stamps()) || searchFeedbackState(t, f.db).LiveUpdated != live {
		t.Error("原样重扫改变字段 xmin、有效署名 xmin、搜索行 UUID、revision 或 live_updated")
	}
	assertEvidenceRows(t, f.db, `SELECT (min(observed_at)>$1::timestamptz)::text FROM tracks`, "true", observed[0])
}

func TestPostgreSQLScanProjectionCoverBinding(t *testing.T) {
	f := newProjectionFixture(t)
	a := newProjectionAlbum("封面", 1)
	key, source := "cover-a", "folder"
	a.bind = func(tx *sql.Tx, id string) error {
		_, err := tx.ExecContext(t.Context(), `INSERT INTO release_artworks(release_id,content_hash,mime_type,width,height,storage_key,source_type)
		VALUES($1,repeat('a',64),'image/png',10,10,$2,$3) ON CONFLICT(release_id) DO UPDATE SET storage_key=EXCLUDED.storage_key,source_type=EXCLUDED.source_type`, id, key, source)
		return err
	}
	f.scan(a)
	for _, tc := range []struct {
		key, source string
		changed     bool
	}{{"cover-b", "folder", true}, {"cover-b", "folder_fallback", true}, {"cover-b", "folder_fallback", false}} {
		before := f.stamps()
		key, source = tc.key, tc.source
		f.scan(a)
		after := f.stamps()
		for _, id := range []string{a.id, a.tracks[0]} {
			old, now := before[id], after[id]
			// 封面是发行的取值，曲目的字段行原样保留。
			if (old.fieldRows != now.fieldRows) != (tc.changed && id == a.id) || old.searchIDs != now.searchIDs || old.revision != now.revision || old.artistRows != now.artistRows {
				t.Errorf("封面 %s/%s 的刷新范围有误，subject %s", key, source, id)
			}
		}
		assertEvidenceRows(t, f.db, `SELECT (value->>'ref'=$2 AND coalesce((value->>'fallback')::bool,false)=$3)::text FROM catalog_field_layers WHERE release_id=$1 AND field='artwork' AND shown`, "true", a.id, key, source == "folder_fallback")
	}
}

func TestPostgreSQLScanProjectionRoleProtection(t *testing.T) {
	f := newProjectionFixture(t)
	const duo = "Aster & Brook"
	credits, tags, main := newProjectionAlbum("署名", 1), newProjectionAlbum("标签", 1), newProjectionAlbum("主艺人", 1)
	credits.observations[0].Credits = []metadata.Credit{{Role: "composer", Name: duo}}
	tags.observations[0].Credits = slices.Clone(credits.observations[0].Credits)
	tags.observations[0].ArtistTagEvidence = []metadata.ArtistTagEvidence{{Role: "composer", TagKey: "COMPOSER", RawValue: duo, SourceKind: "flac"}}
	for _, v := range []struct {
		phase, name string
		want        []string
	}{{"首次", "Artist", []string{"Aster", "Brook"}}, {"提供", duo, []string{duo}}, {"撤下", "Artist", []string{"Aster", "Brook"}}, {"再次原样重扫", "Artist", []string{"Aster", "Brook"}}} {
		main.observations[0].Artist, main.observations[0].AlbumArtist = v.name, v.name
		f.scan(credits, tags, main)
		if v.name == "Artist" {
			assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM artist_credits c JOIN artist_names n ON n.id=c.name_id
				WHERE n.spelling=$1 AND c.role IN ('release_artist','album_artist','track_artist')`, "0", duo)
		}
		for _, a := range []*projectionAlbum{credits, tags} {
			names := projectionStrings(t, f.db, `SELECT credit->>'name' FROM catalog_field_layers f
				CROSS JOIN LATERAL jsonb_array_elements(f.value) WITH ORDINALITY elem(credit,ord)
				WHERE f.track_id=$1 AND f.field='role_credits' AND f.layer='program' AND f.source='role_credit_split' AND credit->>'role'='composer' ORDER BY ord`, a.tracks[0])
			if !slices.Equal(names, v.want) {
				t.Errorf("%s主艺名，%s 程序拆分 %q，期望 %q", v.phase, a.observations[0].Directory, names, v.want)
			}
			got := projectionStrings(t, f.db, `SELECT n.spelling FROM artist_effective_credits c JOIN artist_names n ON n.id=c.name_id
				WHERE c.role='composer' AND c.track_id=$1 ORDER BY position`, a.tracks[0])
			if !slices.Equal(got, v.want) {
				t.Errorf("%s主艺名，%s 有效角色 %q，期望 %q", v.phase, a.observations[0].Directory, got, v.want)
			}
		}
	}
}

func TestPostgreSQLScanProjectionCandidateRollback(t *testing.T) {
	f := newProjectionFixture(t)
	a, b := newProjectionAlbum("回滚", 1), newProjectionAlbum("成功", 1)
	f.scan(a, b)
	before := f.stamps()
	a.observations[0].Title = "消失的曲名"
	b.observations[0].Title = "发布的曲名"
	batch := f.prepare(a, b)
	reject := errors.New("合成候选失败")
	_, err := batch.Persist(t.Context(), 0, func(*sql.Tx, string) error { return reject })
	var rejected *CandidateRejected
	if !errors.As(err, &rejected) || !errors.Is(err, reject) {
		t.Fatalf("候选错误 %v", err)
	}
	if _, err = batch.Persist(t.Context(), 1, nil); err != nil {
		t.Fatal(err)
	}
	f.finish(batch)
	after := f.stamps()
	if after[a.id] != before[a.id] || after[a.tracks[0]] != before[a.tracks[0]] {
		t.Error("失败候选改变投影")
	}
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM catalog_search_values WHERE original_value='发布的曲名'`, "1")
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM tracks WHERE title='消失的曲名'`, "0")
}

func TestPostgreSQLScanProjectionDecisionStatements(t *testing.T) {
	f := newProjectionFixture(t)
	a, b := newProjectionAlbum("甲", 1), newProjectionAlbum("乙", 1)
	feedbackExec(t, f.db, `CREATE TABLE decision_statements(release_id uuid,n int);
	CREATE FUNCTION count_decision_statement() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		INSERT INTO decision_statements SELECT release_id,count(*) FROM inserted GROUP BY release_id; RETURN NULL; END $$;
	CREATE TRIGGER count_decision_statement AFTER INSERT ON release_field_decisions REFERENCING NEW TABLE AS inserted
		FOR EACH STATEMENT EXECUTE FUNCTION count_decision_statement()`)
	for _, a := range []*projectionAlbum{a, b} {
		a.decide = func(c *OrganizedCandidate) {
			c.Decisions = []FieldDecision{
				{Field: "label", Value: "Z", Source: "tag", Confidence: "low", Action: "uncertain_apply", RuleID: "vote", Reason: "tied_candidates", Candidates: []string{"Z", "A"}, CandidateTrackCounts: []int{3, 3}},
				{Field: "mcn", Source: "tag", Confidence: "medium", Action: "auto_apply", RuleID: "per_disc_mcn_v1", Candidates: []string{}, CandidateTrackCounts: []int{}},
				{Field: "year", Value: "2026", Source: "tag", Confidence: "high", Action: "auto_apply", RuleID: "vote"},
				{Field: "title", Value: c.Title, Source: "tag", Confidence: "high", Action: "auto_apply", RuleID: "vote", Candidates: []string{"Z", "A"}, CandidateTrackCounts: []int{4, 1}},
			}
		}
	}
	f.scan(a, b)
	for _, a := range []*projectionAlbum{a, b} {
		assertEvidenceRows(t, f.db, `SELECT array_agg(n)::text FROM decision_statements WHERE release_id=$1`, "{4}", a.id)
		assertEvidenceRows(t, f.db, `SELECT jsonb_agg(jsonb_build_array(field_key,selected_value,selected_value IS NULL,candidates,candidates IS NULL,
			candidate_track_counts,candidate_track_counts IS NULL) ORDER BY field_key)::text FROM release_field_decisions WHERE release_id=$1`,
			fmt.Sprintf(`[["label", null, true, ["Z", "A"], false, [3, 3], false], ["mcn", null, true, [], false, [], false], ["title", "%s", false, ["Z", "A"], false, [4, 1], false], ["year", "2026", false, null, true, null, true]]`, a.observations[0].Album), a.id)
	}
}

func TestPostgreSQLScanProjectionCommitRollback(t *testing.T) {
	f := newProjectionFixture(t)
	a, b := newProjectionAlbum("批首", 1), newProjectionAlbum("批尾", 1)
	f.scan(a, b)
	before := f.stamps()
	rows := projectionBusinessRows(t, f.db)
	live := searchFeedbackState(t, f.db).LiveUpdated
	feedbackExec(t, f.db, `CREATE FUNCTION reject_projection_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'synthetic deferred projection failure'; END $$;
		CREATE CONSTRAINT TRIGGER reject_projection_commit AFTER INSERT ON catalog_search_values
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.original_value='延迟失败') EXECUTE FUNCTION reject_projection_commit()`)
	a.observations[0].Title = "第一首变化"
	b.observations[0].Title = "延迟失败"
	b.observations[0].Artist = "应回滚的新艺人"
	batch := f.prepare(a, b)
	for i := range 2 {
		if _, err := batch.Persist(t.Context(), i, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Finish(t.Context()); err == nil || !strings.Contains(err.Error(), "synthetic deferred projection failure") {
		t.Fatalf("提交错误 %v", err)
	}
	if !maps.Equal(before, f.stamps()) || !slices.Equal(rows, projectionBusinessRows(t, f.db)) || searchFeedbackState(t, f.db).LiveUpdated != live {
		t.Error("批提交失败后，已发布投影、搜索标记或计数与提交前不一致")
	}
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM tracks WHERE title IN ('第一首变化','延迟失败')`, "0")
}

func TestPostgreSQLScanProjectionAttentionDecisionCounts(t *testing.T) {
	f := newProjectionFixture(t)
	a := newProjectionAlbum("待关注", 2)
	counts := []int{1, 1}
	values := []string{"甲厂牌", "乙厂牌"}
	a.decide = func(c *OrganizedCandidate) {
		c.Decisions = append(slices.DeleteFunc(c.Decisions, func(d FieldDecision) bool { return d.Field == "label" }), FieldDecision{
			Field: "label", Value: values[0], Source: "tag", Confidence: "low", Action: "uncertain_apply",
			RuleID: "vote", Reason: "tied_candidates", Candidates: values, CandidateTrackCounts: counts,
		})
	}
	f.scan(a)
	feedbackExec(t, f.db, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status) VALUES('release',$1,1,'fixture','unmatched')`, a.id)
	f.publishSetup()
	before := f.stamps()
	counts = []int{2, 2}
	f.scan(a)
	assertEvidenceRows(t, f.db, `SELECT (basis->'candidate_track_counts')::text FROM catalog_attention_items WHERE release_id=$1 AND field='label' AND kind='uncertain'`, "[2, 2]", a.id)
	if !maps.Equal(before, f.stamps()) {
		t.Error("仅决定候选曲数变化改写了字段、艺人或搜索")
	}
	values = []string{"甲厂牌", "丙厂牌"}
	f.scan(a)
	assertEvidenceRows(t, f.db, `SELECT (basis->'candidates')::text FROM catalog_attention_items WHERE release_id=$1 AND field='label' AND kind='uncertain'`, `["甲厂牌", "丙厂牌"]`, a.id)
}

func TestPostgreSQLScanProjectionRestoredArtistRescan(t *testing.T) {
	f := newProjectionFixture(t)
	a := newProjectionAlbum("证据恢复", 2)
	o := &a.observations[0]
	o.ArtistTagEvidence = []metadata.ArtistTagEvidence{{Role: "track_artist", TagKey: "ARTIST", RawValue: o.Artist, SourceKind: "flac"}}
	f.scan(a)
	before := f.stamps()
	o.ArtistTagEvidence[0].RawValue = "Evidence Artist"
	f.scan(a)
	changed := f.stamps()
	id, sibling := a.tracks[0], a.tracks[1]
	if changed[id].revision != before[id].revision+1 || changed[id].searchIDs == before[id].searchIDs ||
		changed[sibling].searchIDs != before[sibling].searchIDs || changed[a.id].searchIDs != before[a.id].searchIDs {
		t.Error("仅恢复显示艺人的曲目应发布一次搜索")
	}
	assertEvidenceRows(t, f.db, `SELECT original_value FROM catalog_search_values WHERE track_id=$1 AND field='track_artist'`, "Evidence Artist", id)
	live := searchFeedbackState(t, f.db).LiveUpdated
	f.scan(a)
	after := f.stamps()
	for _, subject := range []string{a.id, id, sibling} {
		old, now := changed[subject], after[subject]
		if old != now {
			t.Errorf("相同艺人观察再次扫描，subject %s 字段改写 %t、有效署名改写 %t、搜索改写 %t、revision 增量 %d", subject, old.fieldRows != now.fieldRows, old.artistRows != now.artistRows, old.searchIDs != now.searchIDs, now.revision-old.revision)
		}
	}
	if searchFeedbackState(t, f.db).LiveUpdated != live {
		t.Error("恢复显示艺人后的原样重扫增加了 live_updated")
	}
}
