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

// 同艺人目录的几张因键相连成一项。移走的那张不会再被投影到，留下的要在移走它的同一次投影里重算。
func TestPostgreSQLLocalPendingReleaseRemoved(t *testing.T) {
	db := openLocalPendingConflictDB(t)
	seed := func(t *testing.T) (localPendingConflictFixture, []string, map[string]string) {
		f := localPendingConflictFixture{newLocalScopeFixture(t, db)}
		ids := []string{f.release("合成艺人"), f.release("合成艺人"), f.release("合成艺人")}
		slices.Sort(ids)
		tracks := map[string]string{}
		for i, id := range ids {
			dir := []string{"一", "二", "三"}[i]
			tracks[id] = f.track(id, "合成艺人/"+dir+"/01.flac", "专辑"+dir, "1")
		}
		return f, ids, tracks
	}
	remove := func(f localPendingConflictFixture, release, track string) {
		f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, track)
		f.project(release)
	}

	t.Run("剩下两张重新提出", func(t *testing.T) {
		f, ids, tracks := seed(t)
		// 另一位艺人的目录没有共用的键，不受影响。
		other := []string{f.release("另一位艺人"), f.release("另一位艺人")}
		slices.Sort(other)
		for i, id := range other {
			f.track(id, []string{"另一位艺人/甲/01.flac", "另一位艺人/乙/01.flac"}[i], []string{"专辑甲", "专辑乙"}[i], "1")
		}
		f.project(other[0])
		untouched := f.open(other[0])
		f.project(ids[0])
		old := f.requireCurrent(ids[0], f.scope(ids[0], ids...))
		remove(f, ids[0], tracks[ids[0]])
		f.requireClosed(old.id)
		f.requireCurrent(ids[1], f.scope(ids[1], ids[1:]...))
		if after := f.open(other[0]); after.id != untouched.id || !slices.Equal(after.members, other) {
			t.Fatalf("没有关系的归组项由 %+v 变成 %+v", untouched, after)
		}
	})

	t.Run("只剩一张时作废", func(t *testing.T) {
		f, ids, tracks := seed(t)
		f.project(ids[0])
		old := f.open(ids[0])
		remove(f, ids[0], tracks[ids[0]])
		next := f.open(ids[1])
		remove(f, ids[1], tracks[ids[1]])
		f.requireClosed(old.id)
		f.requireClosed(next.id)
		f.requireOpenCount(0)
	})

	t.Run("已有结论的不重新提出", func(t *testing.T) {
		f, ids, tracks := seed(t)
		// 剩下的两张先单独有过结论，后来的第三张并进来又移走。
		f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, tracks[ids[0]])
		f.project(ids[1])
		decided := f.open(ids[1])
		f.exec(`UPDATE curation_pending_items SET status='resolved',resolution='kept',resolved_at=now() WHERE id=$1`, decided.id)
		f.exec(`UPDATE tracks SET source_status='present' WHERE id=$1`, tracks[ids[0]])
		f.project(ids[0])
		merged := f.open(ids[0])
		remove(f, ids[0], tracks[ids[0]])
		f.requireClosed(merged.id)
		f.requireOpenCount(0)
		var resolution string
		if err := f.tx.QueryRowContext(t.Context(), `SELECT resolution FROM curation_pending_items WHERE id=$1`, decided.id).Scan(&resolution); err != nil || resolution != "kept" {
			t.Fatalf("原结论变成 %q，%v", resolution, err)
		}
	})

	t.Run("共用一张的两项都重算", func(t *testing.T) {
		f := localPendingConflictFixture{newLocalScopeFixture(t, db)}
		var ids []string
		for range 5 {
			ids = append(ids, f.release("合成艺人"))
		}
		slices.Sort(ids)
		var shared string
		for i, dir := range []string{"甲/一", "甲/二", "乙/三", "乙/一", "乙/二"} {
			track := f.track(ids[i], dir+"/01.flac", "专辑"+dir, "1")
			if i == 2 {
				shared = track
			}
		}
		f.project(ids[3])
		right := f.requireCurrent(ids[2], f.scope(ids[3], ids[2:]...))
		// 共用的一张搬到左边。先收起右边那项再放回来，得到两项都记着这一张的状态。
		f.exec(`UPDATE curation_pending_items SET status='resolved',resolution='inputs_changed',resolved_at=now() WHERE id=$1`, right.id)
		f.exec(`UPDATE tracks SET relative_path='甲/三/01.flac' WHERE id=$1`, shared)
		f.project(ids[0])
		left := f.requireCurrent(ids[0], f.scope(ids[0], ids[:3]...))
		f.exec(`UPDATE curation_pending_items SET status='waiting_model',resolution=NULL,resolved_at=NULL WHERE id=$1`, right.id)
		remove(f, ids[2], shared)
		f.requireClosed(left.id)
		f.requireClosed(right.id)
		f.requireCurrent(ids[0], f.scope(ids[0], ids[:2]...))
		f.requireCurrent(ids[3], f.scope(ids[3], ids[3:]...))
		f.requireOpenCount(2)
	})
}

type localPendingConflictFixture struct{ *localScopeFixture }

func (f localPendingConflictFixture) requireOpenCount(want int) {
	f.t.Helper()
	var n int
	if err := f.tx.QueryRowContext(f.t.Context(), `SELECT count(*) FROM curation_pending_items WHERE kind='local_cleanup' AND status<>'resolved'`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	if n != want {
		f.t.Fatalf("未结束的归组项 %d 条，期望 %d", n, want)
	}
}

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
