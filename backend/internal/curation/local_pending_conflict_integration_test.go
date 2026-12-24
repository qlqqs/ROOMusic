package curation

import (
	"database/sql"
	"encoding/json"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func TestPostgreSQLLocalPendingReplacesItemFromEarlierPage(t *testing.T) {
	f := newLocalPendingConflictFixture(t)
	a, b, track := f.albums()
	f.project(a)
	historical := f.open(a)
	f.exec(`UPDATE track_observations SET value='现有专辑' WHERE track_id=$1 AND field_name='album'`, track)
	f.project(a)
	stale := f.open(a)
	if historical.id == stale.id {
		t.Fatal("更新输入后应生成另一条待整理项")
	}
	f.requireClosed(historical.id)
	f.track(b, "合成专辑/二/01.flac", "现有专辑", "1")
	scope := f.scope(b, a, b)

	f.project(b)
	current := f.requireCurrent(a, scope)
	f.requireClosed(stale.id)
	before := f.snapshot()
	f.project(a)
	if f.snapshot() != before {
		t.Fatalf("再次投影 A 改写了待整理项，当前项为 %s", current.id)
	}
}

func TestPostgreSQLLocalPendingReopensInputsChangedItem(t *testing.T) {
	f := newLocalPendingConflictFixture(t)
	a, b, _ := f.albums()
	track := f.track(b, "合成专辑/二/01.flac", "原始专辑", "1")
	f.project(a)
	historical := f.open(a)

	f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, track)
	f.project(a)
	stale := f.open(a)
	f.requireClosed(historical.id)
	f.exec(`UPDATE tracks SET source_status='present' WHERE id=$1`, track)
	scope := f.scope(b, a, b)
	if scope.itemID() != historical.id {
		t.Fatal("恢复 B 后的范围应与已结束项的范围相同")
	}

	f.project(b)
	f.requireCurrent(a, scope)
	f.requireClosed(stale.id)
}

func TestPostgreSQLLocalPendingPreservesDecisions(t *testing.T) {
	db := openLocalPendingConflictDB(t)
	for _, decision := range []string{"local_cleanup", "undetermined", "kept"} {
		t.Run(decision, func(t *testing.T) {
			f := localPendingConflictFixture{newLocalScopeFixture(t, db)}
			a, b, _ := f.albums()
			track := f.track(b, "合成专辑/二/01.flac", "原始专辑", "1")
			f.project(a)
			item := f.open(a)
			f.exec(`UPDATE curation_pending_items SET status='resolved',resolution=$2,resolved_at=now() WHERE id=$1`, item.id, decision)
			before := f.snapshot()

			// 更改文件证据中的标签，保留完全相同的物理文件集合。
			f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,value,source_kind)
 VALUES($1,$2,'title','更新的曲名','tag')`, track, f.scan)
			scope := f.scope(b, a, b)
			if scope.itemID() == item.id {
				t.Fatal("更新标签后应产生不同的待整理项 ID")
			}
			f.project(b)
			if f.snapshot() != before {
				t.Fatalf("投影 B 改写了已有的 %s 决定或生成了新项", decision)
			}
		})
	}
}

type localPendingConflictFixture struct{ *localScopeFixture }

func openLocalPendingConflictDB(t *testing.T) *sql.DB {
	t.Helper()
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "roomusic_local_pending_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func newLocalPendingConflictFixture(t *testing.T) localPendingConflictFixture {
	t.Helper()
	return localPendingConflictFixture{newLocalScopeFixture(t, openLocalPendingConflictDB(t))}
}

func (f localPendingConflictFixture) albums() (a, b, track string) {
	ids := []string{f.release("合成艺人"), f.release("合成艺人")}
	slices.Sort(ids)
	a, b = ids[0], ids[1]
	return a, b, f.track(a, "合成专辑/一/01.flac", "原始专辑", "")
}

func (f localPendingConflictFixture) project(release string) {
	f.t.Helper()
	if err := ProjectLocalItems(f.t.Context(), f.tx, []string{release}, nil); err != nil {
		f.t.Fatalf("投影发行 %s: %v", release, err)
	}
}

func (f localPendingConflictFixture) scope(release string, members ...string) localAlbum {
	f.t.Helper()
	scopes, err := localScopes(f.t.Context(), f.tx, []string{release}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	if len(scopes) != 1 || !slices.Equal(scopes[0].ReleaseIDs, members) {
		f.t.Fatalf("从 %s 读取了 %d 个范围，预期一个范围包含 %v", release, len(scopes), members)
	}
	return scopes[0]
}

type localPendingRow struct {
	id, digest, status, resolution string
	ruleVersion                    int16
	members                        []string
}

func (f localPendingConflictFixture) open(target string) localPendingRow {
	f.t.Helper()
	var item localPendingRow
	var count int
	var members []byte
	err := f.tx.QueryRowContext(f.t.Context(), `SELECT id::text,input_digest,status,coalesce(resolution,''),rule_version,member_release_ids,count(*) OVER ()
 FROM curation_pending_items WHERE kind='local_cleanup' AND status<>'resolved' AND target_id=$1`, target).
		Scan(&item.id, &item.digest, &item.status, &item.resolution, &item.ruleVersion, &members, &count)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := json.Unmarshal(members, &item.members); err != nil {
		f.t.Fatal(err)
	}
	if count != 1 || item.status != "waiting_model" || item.resolution != "" {
		f.t.Fatalf("预期一条 waiting_model 且无决定的项，得到 %d 条，首条为 %+v", count, item)
	}
	return item
}

func (f localPendingConflictFixture) requireCurrent(target string, scope localAlbum) localPendingRow {
	f.t.Helper()
	item := f.open(target)
	if item.id != scope.itemID() || item.digest != operations.Fingerprint(scope) ||
		item.ruleVersion != LocalRuleVersion || !slices.Equal(item.members, scope.ReleaseIDs) {
		f.t.Fatalf("未结束项 %+v 与当前范围 %v 不符，预期 ID 为 %s", item, scope.ReleaseIDs, scope.itemID())
	}
	return item
}

func (f localPendingConflictFixture) requireClosed(id string) {
	f.t.Helper()
	var status, resolution string
	err := f.tx.QueryRowContext(f.t.Context(), `SELECT status,coalesce(resolution,'') FROM curation_pending_items WHERE id=$1`, id).
		Scan(&status, &resolution)
	if err != nil {
		f.t.Fatal(err)
	}
	if status != "resolved" || resolution != "inputs_changed" {
		f.t.Fatalf("%s 为 %s/%s，预期 resolved/inputs_changed", id, status, resolution)
	}
}

func (f localPendingConflictFixture) snapshot() string {
	f.t.Helper()
	var records string
	err := f.tx.QueryRowContext(f.t.Context(), `SELECT coalesce(jsonb_agg(to_jsonb(p) ORDER BY id),'[]')::text
 FROM curation_pending_items p WHERE kind='local_cleanup'`).Scan(&records)
	if err != nil {
		f.t.Fatal(err)
	}
	return records
}
