package app

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLCurationEditionFieldSteps(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		manual, basicFilled       bool
		editionFilled, suppressed bool
		lowerLayerChanges         bool
	}{
		{name: "程序匹配写入两步"},
		{name: "管理员选版写入两步", manual: true},
		{name: "第一步无空缺", basicFilled: true},
		{name: "第二步无空缺", manual: true, editionFilled: true},
		{name: "第二步部分受抑制且下层值变化", suppressed: true, lowerLayerChanges: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProgramFixture(t)
			f.enable(t)
			app := f.application
			track, remote := f.tagged(t)
			remote.Disambiguation = "欧洲首版"
			f.source.releases[remote.ID] = remote
			mustExec(t, app, `UPDATE tracks SET duration_seconds=100 WHERE id=$1`, track)
			if tc.basicFilled {
				mustExec(t, app, `UPDATE releases SET album_artist=artist WHERE id=$1`, f.a)
			} else {
				mustExec(t, app, `UPDATE releases SET title='Unknown Album',album_artist='',year=NULL WHERE id=$1`, f.a)
			}
			if tc.editionFilled {
				mustExec(t, app, `UPDATE releases SET label=$2,catalog_number=$3,barcode=$4,edition=$5 WHERE id=$1`,
					f.a, remote.Labels[0].Name, remote.Labels[0].CatalogNumber, remote.Barcode, remote.Disambiguation)
			}
			if tc.suppressed {
				op := f.apply(t, f.a, "musicbrainz", "", map[string]any{"barcode": remote.Barcode})
				f.undo(t, op)
			}
			readFields := func() map[string]any {
				t.Helper()
				var response struct {
					Fields []struct {
						Field     string
						Effective any `json:"effective_value"`
					}
				}
				getJSON(t, app, &f.admin, "/api/v1/releases/"+f.a+"/corrections", &response)
				values := map[string]any{}
				for _, field := range response.Fields {
					values[field.Field] = field.Effective
				}
				return values
			}
			original := readFields()
			var selectedOps []string
			if tc.manual {
				ctx := t.Context()
				evidence, err := f.writer.LoadCurationEvidence(ctx, []string{f.a})
				requireCurationOK(t, err)
				e := evidence[f.a]
				requireCurationOK(t, curation.SaveWorkState(ctx, app.database, curation.WorkState{
					Subject: "release", TargetID: f.a, Status: "conflict", InputDigest: program.ReleaseDigest(e),
					FileDigest: e.FileDigest, RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion,
				}))
				checked := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
				snapshot := uuid.New()
				candidates, err := json.Marshal([]program.Candidate{{Source: "musicbrainz", ExternalID: remote.ID, Method: "tag_id",
					Entity: "release", Title: remote.Title, Artist: "Artist A", ReleaseGroupID: remote.Group.ID, TrackCount: 1}})
				requireCurationOK(t, err)
				requireCurationOK(t, curation.SaveReleaseMatchResult(ctx, app.database, f.a, curation.ReleaseMatchResult{
					Source: "musicbrainz", Status: "conflict", CheckedAt: &checked, SnapshotID: snapshot, Candidates: candidates,
				}))
				choice := curation.MatchChoice{Source: "musicbrainz", SnapshotID: snapshot, ExternalID: remote.ID}
				key := uuid.New()
				matcher := program.NewModelMatcher(app.database, f.writer, f.gate)
				_, err = matcher.SelectMatch(ctx, f.a, f.admin.id, key, choice)
				requireCurationOK(t, err)
				response := app.request(t, "POST", curationBase+"/releases/"+f.a+"/match-selection", choice, &f.admin, idempotencyHeader(key))
				if response.Code != 200 {
					t.Fatalf("管理员选版 HTTP %d：%s", response.Code, response.Body)
				}
				var selected curation.ReleaseMatchResult
				requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &selected))
				if selected.Selection == nil {
					t.Fatalf("缺少选版结果：%s", response.Body)
				}
				selectedOps = selected.Selection.OperationIDs
			} else {
				f.sourceEnabled(t, "lrclib", false)
				f.run(t)
				f.assertRelease(t, f.a, "matched", "tag_id")
			}
			link := f.linkOwner(t, f.a)
			type step struct {
				ID     string
				Fields []string
			}
			var steps []step
			raw := programString(t, app, `SELECT coalesce(jsonb_agg(jsonb_build_object('id',o.id,'fields',f.keys) ORDER BY o.result_revision),'[]')
FROM operations o CROSS JOIN LATERAL (
 SELECT array_agg(k ORDER BY k) keys FROM jsonb_object_keys(o.after_state->'fields') k
) f WHERE o.target_id=$1 AND o.operation_type='release_auto_correction'
AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id)`, f.a)
			requireCurationOK(t, json.Unmarshal([]byte(raw), &steps))
			editionFields := []string{"barcode", "catalog_number", "edition", "label"}
			if tc.suppressed {
				editionFields = editionFields[1:]
			}
			var want [][]string
			if !tc.basicFilled {
				want = append(want, []string{"album_artist", "title", "year"})
			}
			if !tc.editionFilled {
				want = append(want, editionFields)
			}
			var got [][]string
			for _, s := range steps {
				got = append(got, s.Fields)
				if tc.manual && !slices.Contains(selectedOps, s.ID) {
					t.Errorf("选版响应未列出字段操作 %s：%v", s.ID, selectedOps)
				}
				if !tc.manual {
					f.assertCount(t, 1, `SELECT count(*) FROM operations_match_writes WHERE operation_id=$1 AND match_operation_id=$2`, s.ID, link)
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("字段操作分步 %v，期望 %v", got, want)
			}
			if tc.editionFilled {
				return
			}
			editionOp := steps[len(steps)-1].ID
			after := readFields()
			for field, value := range map[string]any{"title": remote.Title, "album_artist": "Artist A", "label": remote.Labels[0].Name,
				"catalog_number": remote.Labels[0].CatalogNumber, "edition": remote.Disambiguation} {
				if after[field] != value {
					t.Errorf("写入后 %s = %v，期望 %v", field, after[field], value)
				}
			}
			if !tc.basicFilled && after["year"] != float64(2020) {
				t.Errorf("第一步未写入年份：%v", after["year"])
			}
			if tc.suppressed {
				if after["barcode"] != original["barcode"] {
					t.Errorf("写入了受抑制的条码：%v", after["barcode"])
				}
			} else if after["barcode"] != remote.Barcode {
				t.Errorf("第二步未写入条码：%v", after["barcode"])
			}
			if tc.lowerLayerChanges {
				mustExec(t, app, `UPDATE releases SET catalog_number='新扫描目录号' WHERE id=$1`, f.a)
				var revision int
				requireCurationOK(t, app.database.QueryRow(`SELECT edit_revision FROM releases WHERE id=$1`, f.a).Scan(&revision))
				f.correct(t, f.a, revision, map[string]any{"label": setChange("新人工厂牌")})
				original["catalog_number"], original["label"] = "新扫描目录号", "新人工厂牌"
			}

			f.undo(t, editionOp)
			reverted := readFields()
			for _, field := range []string{"label", "catalog_number", "barcode", "edition"} {
				if reverted[field] != original[field] {
					t.Errorf("撤销第二步后 %s = %v，期望 %v", field, reverted[field], original[field])
				}
			}
			for _, field := range []string{"title", "album_artist", "year"} {
				if reverted[field] != after[field] {
					t.Errorf("撤销第二步改动第一步的 %s：%v → %v", field, after[field], reverted[field])
				}
			}
			f.assertCount(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2 AND operation_id=$3`, f.a, remote.ID, link)
			f.assertCount(t, len(editionFields), `SELECT count(*) FROM curation_suppressions s JOIN operations undo ON undo.id=s.operation_id WHERE undo.reverts_operation_id=$1`, editionOp)
			if !tc.basicFilled {
				f.assertCount(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, steps[0].ID)
			}
		})
	}
}

func TestPostgreSQLCurationEditionFieldsRespectInFlightEdits(t *testing.T) {
	f := newProgramFixture(t)
	app := f.application
	f.enable(t)
	f.sourceEnabled(t, "lrclib", false)
	track, remote := f.tagged(t)
	remote.Disambiguation = "合成版本"
	f.source.releases[remote.ID] = remote
	mustExec(t, app, `UPDATE releases SET year=NULL WHERE id=$1`, f.a)
	mustExec(t, app, `UPDATE tracks SET duration_seconds=100 WHERE id=$1`, track)
	requested, resume := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-resume:
		default:
			close(resume)
		}
	}()
	f.source.hook = func(method string) error {
		if method == "ReleaseByID" {
			select {
			case <-requested:
			default:
				close(requested)
				<-resume
			}
		}
		return nil
	}
	f.start(t)
	select {
	case <-requested:
	case <-time.After(10 * time.Second):
		t.Fatal("未发起标签发行查询")
	}
	// 上游响应返回前，扫描和人工操作分别占用版次字段。
	mustExec(t, app, `UPDATE releases SET catalog_number=$2 WHERE id=$1`, f.a, remote.Labels[0].CatalogNumber)
	f.correct(t, f.a, 1, map[string]any{"label": setChange("人工指定厂牌")})
	close(resume)
	f.clock.wait(t)

	// 下一轮使用最新证据完成匹配，版次操作的后态不包含被占用的字段。
	f.clock.advance(t, time.Minute)
	f.assertRelease(t, f.a, "matched", "tag_id")
	f.assertCount(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND label='人工指定厂牌'
AND catalog_number=$2 AND barcode=$3 AND edition=$4 AND year=2020`, f.a, remote.Labels[0].CatalogNumber, remote.Barcode, remote.Disambiguation)
	f.assertCount(t, 0, `SELECT count(*) FROM operations WHERE target_id=$1 AND operation_type='release_auto_correction'
AND (after_state->'fields') ?| ARRAY['label','catalog_number']`, f.a)
	f.assertCount(t, 1, `SELECT count(*) FROM operations WHERE target_id=$1 AND operation_type='release_auto_correction'
AND (after_state->'fields') ?& ARRAY['barcode','edition']`, f.a)
}
