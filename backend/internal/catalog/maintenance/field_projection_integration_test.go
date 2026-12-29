package maintenance

import (
	"io"
	"log/slog"
	"testing"
)

func TestPostgreSQLFieldProjectionMaintenanceBatches(t *testing.T) {
	for _, capability := range []string{"search", "artists"} {
		t.Run(capability, func(t *testing.T) {
			f := newFixture(t, 1)
			f.exec(`UPDATE tracks SET title='旧库待回填曲目' WHERE medium_id=$1`, f.medium)
			if n := f.count(`SELECT count(*) FROM catalog_field_layers WHERE release_id=$1`, f.release); n != 0 {
				t.Fatalf("旧库夹具意外包含 %d 行取值缓存", n)
			}
			if err := Initialize(f.ctx, f.db); err != nil {
				t.Fatal(err)
			}
			conn := f.lease()
			defer releaseLease(conn, f.leaseKey)
			switch capability {
			case "search":
				if err := runSearchLocked(f.ctx, conn, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
					t.Fatal(err)
				}
			case "artists":
				state := f.artistState()
				if err := discoverArtists(f.ctx, conn, state, false); err != nil {
					t.Fatal(err)
				}
				f.artistBatch(conn, state, 1)
			}
			if n := f.count(`SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND field='title'
				AND layer='scan' AND valid AND shown AND ((track_id IS NULL AND value='"繁體發行"')
				OR (track_id IS NOT NULL AND value='"旧库待回填曲目"'))`, f.release); n != 2 {
				t.Errorf("%s 回填留下 %d 行有效扫描标题，期望 2 行", capability, n)
			}
			if n := f.count(`SELECT count(*) FROM release_effective r JOIN media m ON m.release_id=r.id
				JOIN track_effective t ON t.medium_id=m.id WHERE r.id=$1 AND r.title='繁體發行' AND t.title='旧库待回填曲目'`, f.release); n != 1 {
				t.Errorf("%s 回填后显示视图未同时读到发行和曲目标题", capability)
			}
		})
	}
}

// 规则升级让每张发行都重算一遍，但只写取值真正不同的行。
func TestPostgreSQLFieldProjectionUpgradeWritesOnlyChanges(t *testing.T) {
	f := newFixture(t, 4)
	f.emptyRelease("ffffffff-ffff-4fff-8fff-ffffffffffff")
	if err := Initialize(f.ctx, f.db); err != nil {
		t.Fatal(err)
	}
	f.run()
	content := func() string {
		t.Helper()
		var rows string
		if err := f.db.QueryRowContext(f.ctx, `SELECT string_agg(to_jsonb(f)::text,E'\n' ORDER BY to_jsonb(f)::text) FROM catalog_field_layers f`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	want := content()
	// 每条写入语句登记一次，没有写到行时行数为 0。
	f.exec(`CREATE TABLE test_layer_writes(op text NOT NULL, written integer NOT NULL);
		CREATE FUNCTION test_log_layer_writes() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO test_layer_writes SELECT TG_OP,count(*) FROM changed;
			RETURN NULL;
		END $$;
		CREATE TRIGGER test_log_insert AFTER INSERT ON catalog_field_layers REFERENCING NEW TABLE AS changed
			FOR EACH STATEMENT EXECUTE FUNCTION test_log_layer_writes();
		CREATE TRIGGER test_log_update AFTER UPDATE ON catalog_field_layers REFERENCING NEW TABLE AS changed
			FOR EACH STATEMENT EXECUTE FUNCTION test_log_layer_writes();
		CREATE TRIGGER test_log_delete AFTER DELETE ON catalog_field_layers REFERENCING OLD TABLE AS changed
			FOR EACH STATEMENT EXECUTE FUNCTION test_log_layer_writes();`)
	upgrade := func() {
		t.Helper()
		f.exec(`UPDATE catalog_projection_state SET search_projection_version=search_projection_version-1,
			published_search_projection_version=published_search_projection_version-1 WHERE capability IN ('search','artists')`)
		f.exec(`DELETE FROM test_layer_writes`)
		if err := Initialize(f.ctx, f.db); err != nil {
			t.Fatal(err)
		}
		if f.state().Ready() || f.artistState().Ready() {
			t.Fatal("版本升级没有登记重建")
		}
		f.run()
		if !f.state().Ready() || !f.artistState().Ready() {
			t.Fatal("重建没有发布")
		}
		if refreshes := f.count(`SELECT count(*) FROM test_layer_writes WHERE op='INSERT'`); refreshes == 0 {
			t.Fatal("重建没有重算字段层")
		}
	}
	written := func(op string) int64 {
		t.Helper()
		return f.count(`SELECT coalesce(sum(written),0) FROM test_layer_writes WHERE op=$1`, op)
	}

	upgrade()
	if inserted, updated, deleted := written("INSERT"), written("UPDATE"), written("DELETE"); inserted+updated+deleted != 0 {
		t.Errorf("取值没有变化的全库重算插入 %d 行、更新 %d 行、删除 %d 行", inserted, updated, deleted)
	}
	if content() != want {
		t.Error("取值没有变化的全库重算改了内容")
	}

	// 旧版本少算显示名、多存一个已撤掉的字段，曲名的层序也不同。
	f.exec(`DELETE FROM catalog_field_layers WHERE field='album_title'`)
	missing := f.count(`SELECT sum(written) FROM test_layer_writes WHERE op='DELETE'`)
	f.exec(`INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
		SELECT id,'retired_field','scan','',3,'"旧值"',true,true FROM releases`)
	f.exec(`UPDATE catalog_field_layers SET rank=rank+1 WHERE field='title' AND track_id IS NOT NULL`)
	retired := f.count(`SELECT count(*) FROM releases`)
	reordered := f.count(`SELECT count(*) FROM catalog_field_layers WHERE field='title' AND track_id IS NOT NULL`)
	if missing == 0 || reordered == 0 {
		t.Fatalf("夹具没有造出旧版本内容：缺 %d 行，层序不同 %d 行", missing, reordered)
	}
	upgrade()
	if inserted, updated, deleted := written("INSERT"), written("UPDATE"), written("DELETE"); inserted != missing || updated != reordered || deleted != retired {
		t.Errorf("全库重算插入 %d 行、更新 %d 行、删除 %d 行，期望 %d、%d、%d", inserted, updated, deleted, missing, reordered, retired)
	}
	if content() != want {
		t.Error("全库重算后的内容与新版本从头算出的不同")
	}
}
