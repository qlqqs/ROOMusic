package stewardtools

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLStewardReviewNamedFieldEvidence(t *testing.T) {
	db, group, release, track, _ := catalogToolFixture(t)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const reviewer = "synthetic-reviewer-name"
	actor, correction, review, foreignRelease, foreignMedium := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'synthetic','admin')`, actor, reviewer)
	exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id,origin)
		VALUES($1,$2,'release_auto_correction','release',$3,$1,'fixture',1,2,'{}','{}','{}','fixture','{"provider":"synthetic-model"}'),
		      ($4,$2,'release_issue_review','release',$3,$4,'fixture',2,3,'{}','{}','{}','fixture','{}')`, correction, actor, release, review)
	exec(`INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
		SELECT $1,$2,'另一张合成发行',artist,source_root_id,'foreign-album','foreign-anchor',candidate_kind FROM releases WHERE id=$3`, foreignRelease, group, release)
	exec(`INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, foreignMedium, foreignRelease)
	exec(`UPDATE tracks SET medium_id=$1 WHERE relative_path='album/01.flac'`, foreignMedium)
	exec(`UPDATE tracks SET source_status='missing' WHERE relative_path='album/02.flac'`)
	exec(`UPDATE releases SET barcode='000111',genres=ARRAY['爵士','摇滚'],label='扫描厂牌' WHERE id=$1`, release)
	exec(`INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates)
		VALUES($1,'title','"合成专辑"','tag','high','auto_apply','synthetic','["合成专辑"]'),
		      ($1,'label','"扫描厂牌"','tag','high','auto_apply','synthetic','["扫描厂牌"]')`, release)
	exec(`INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,'barcode','library_evidence','set','"000222"',$2,'"000111"',1),
		      ($1,'genre','library_evidence','set','["爵士","融合爵士"]',$2,'["爵士","摇滚"]',1),
		      ($1,'label','library_evidence','set','"生效厂牌"',$2,'"扫描厂牌"',1)`, release, correction)
	exec(`INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,'barcode','musicbrainz','set','"000333"',$2,'"000111"',4),
		      ($1,'genre','musicbrainz','set','["流行","民谣"]',$2,'["爵士","摇滚"]',4),
		      ($1,'label','musicbrainz','set','"过期外部厂牌"',$2,'"旧扫描厂牌"',4)`, release, correction)
	exec(`INSERT INTO track_unscoped_model_values(track_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,'title','library_evidence','set','"模型曲名"',$2,'"合成曲目"',1)`, track, correction)
	exec(`INSERT INTO track_external_values(track_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,'title','musicbrainz','set','"外部曲名"',$2,'"合成曲目"',4)`, track, correction)
	exec(`INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
		VALUES('release',$1,1,'synthetic-review-evidence','unmatched'),('release',$2,1,'synthetic-review-evidence','unmatched')`, release, foreignRelease)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := governance.RefreshFieldLayers(ctx, tx, []string{release, foreignRelease}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	const rejected = "model_rejected"
	barcodeIssue := rejected + ":barcode"
	exec(`INSERT INTO catalog_attention_items(release_id,track_id,field,kind,basis)
		VALUES($1,NULL,'barcode','model_rejected','{"shown":"000222"}'),
		      ($1,NULL,'genre','model_rejected','{"shown":["爵士","融合爵士"]}'),
		      ($1,$2,'title','model_rejected','{"shown":"模型曲名"}')`, release, track)
	exec(`INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id)
		SELECT release_id,$2,basis,$3 FROM catalog_attention_items WHERE release_id=$1 AND track_id IS NULL AND field='barcode' AND kind='model_rejected'`, release, barcodeIssue, review)

	store, issues := catalog.NewStore(db), governance.NewStore(db)
	read := func(t *testing.T, input map[string]any) ([]byte, error) {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		targets, err := ReadReviewTargets(ctx, store, issues, raw)
		if err != nil {
			return nil, err
		}
		raw, err = json.Marshal(targets)
		if err != nil {
			t.Fatal(err)
		}
		assertSafeCatalogOutput(t, raw)
		for _, private := range []string{"relative_path", "relative_directory", "/synthetic-only/", "album/00.flac", "album/02.flac",
			"reviewer", actor, reviewer, "synthetic-private-lyrics", "synthetic-proposed-lyrics", "lyrics_source", `"candidates"`} {
			if strings.Contains(string(raw), private) {
				t.Errorf("字段证据泄露 %q：%s", private, raw)
			}
		}
		return raw, nil
	}
	type layer struct {
		value string
		shown bool
		valid bool
	}
	trackIssue := rejected + ":" + track + ":title"
	for _, tc := range []struct {
		name, releaseID, trackID, field, issue, status, current string
		count                                                   int
		changes                                                 map[string]any
		layers                                                  map[string]layer
	}{
		{name: "review_barcode", releaseID: release, field: "barcode", issue: barcodeIssue, status: "reviewed",
			layers: map[string]layer{"scan": {`"000111"`, false, true}, "model": {`"000222"`, true, true}, "external": {`"000333"`, false, true}}},
		{name: "review_genres", releaseID: release, field: "genre", issue: rejected + ":genre", status: "open",
			layers: map[string]layer{"scan": {`["爵士","摇滚"]`, false, true}, "model": {`["爵士","融合爵士"]`, true, true}, "external": {`["流行","民谣"]`, false, true}}},
		{name: "review_track_title", releaseID: release, trackID: track, field: "title", issue: trackIssue, status: "open", current: "模型曲名",
			layers: map[string]layer{"scan": {`"合成曲目"`, false, true}, "model": {`"模型曲名"`, true, true}, "external": {`"外部曲名"`, false, true}}},
		{name: "correct_label", releaseID: release, field: "label", current: "生效厂牌",
			changes: map[string]any{"label": map[string]string{"mode": "set", "value": "建议厂牌"}},
			layers:  map[string]layer{"scan": {`"扫描厂牌"`, false, true}, "model": {`"生效厂牌"`, true, true}, "external": {`"过期外部厂牌"`, false, false}}},
		{name: "correct_lyrics", releaseID: release, trackID: track,
			changes: map[string]any{"lyrics": map[string]string{"mode": "set", "value": "synthetic-proposed-lyrics"}}},
		{name: "review_missing_tracks", releaseID: release, issue: "missing_tracks", status: "open", count: 1},
		{name: "issue_not_found", releaseID: release, issue: rejected + ":year"},
		{name: "foreign_track_issue", releaseID: foreignRelease, issue: trackIssue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := map[string]any{"release_id": tc.releaseID}
			if tc.issue != "" {
				input["issue"] = tc.issue
			} else {
				input["changes"] = tc.changes
				if tc.trackID != "" {
					input["track_id"] = tc.trackID
				}
			}
			raw, err := read(t, input)
			if err != nil {
				t.Fatal(err)
			}
			var targets []struct {
				Type, ID, Source string
				Revision         int64
				Data             map[string]any
			}
			if err := json.Unmarshal(raw, &targets); err != nil {
				t.Fatal(err)
			}
			wantTargets := 1
			if tc.trackID != "" {
				wantTargets++
			}
			if len(targets) != wantTargets || targets[0].Type != "release" || targets[0].ID != tc.releaseID {
				t.Fatalf("发行目标与数量不符：%s", raw)
			}
			for _, target := range targets {
				if target.Source != "catalog_read_summary" || target.Revision < 1 {
					t.Errorf("目标缺少来源或版本：%+v", target)
				}
			}
			wantData := map[string]any{}
			if tc.trackID != "" {
				if len(targets[0].Data) != 0 || targets[1].Type != "track" || targets[1].ID != tc.trackID {
					t.Fatalf("仅曲目应带字段明细：%s", raw)
				}
				wantData["release_id"] = tc.releaseID
			}
			if tc.status != "" {
				issue := map[string]any{"key": tc.issue, "kind": rejected, "status": tc.status}
				if tc.count > 0 {
					issue["kind"] = "missing"
					issue["count"] = float64(tc.count)
				} else {
					issue["field"] = tc.field
					issue["reason_codes"] = []any{rejected}
				}
				wantData["issue"] = issue
			}
			if tc.current != "" {
				wantData["current"] = []any{map[string]any{"field": tc.field, "value": tc.current, "source": "catalog_effective_untrusted"}}
			}
			if tc.name == "correct_label" {
				wantData["fields"] = []any{map[string]any{"field": tc.field, "source": "tag", "confidence": "high", "candidate_count": float64(1), "consistent": true}}
			}
			data := targets[len(targets)-1].Data
			if len(tc.layers) != 0 {
				layers, ok := data["layers"].([]any)
				if !ok || len(layers) != len(tc.layers) {
					t.Fatalf("字段层数不符：%s", raw)
				}
				seen := make(map[string]bool, len(layers))
				for _, value := range layers {
					row, ok := value.(map[string]any)
					if !ok {
						t.Fatalf("字段层应为对象：%v", value)
					}
					name, _ := row["layer"].(string)
					want, ok := tc.layers[name]
					if !ok || seen[name] {
						t.Fatalf("多出或重复的字段层：%v", row)
					}
					seen[name] = true
					var wantValue any
					if err := json.Unmarshal([]byte(want.value), &wantValue); err != nil {
						t.Fatal(err)
					}
					wantRow := map[string]any{"field": tc.field, "layer": name, "value": wantValue, "source": "catalog_" + name + "_untrusted", "shown": want.shown, "valid": want.valid}
					if name == "external" {
						wantRow["external_source"] = "musicbrainz"
					}
					if !reflect.DeepEqual(row, wantRow) {
						t.Errorf("字段层 = %v，期望 %v", row, wantRow)
					}
				}
				delete(data, "layers")
			}
			if !reflect.DeepEqual(data, wantData) {
				t.Errorf("证据明细 = %v，期望 %v", data, wantData)
			}
		})
	}
	t.Run("correct_foreign_track", func(t *testing.T) {
		raw, err := read(t, map[string]any{"release_id": foreignRelease, "track_id": track,
			"changes": map[string]any{"title": map[string]string{"mode": "set", "value": "建议曲名"}}})
		if !errors.Is(err, catalog.ErrTrackNotFound) || raw != nil {
			t.Fatalf("跨发行曲目修正应返回 ErrTrackNotFound，证据=%s，错误=%v", raw, err)
		}
	})
}
