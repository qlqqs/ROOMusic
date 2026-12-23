package program

import (
	"fmt"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLAttentionModelSettingsDeferRefresh(t *testing.T) {
	f := newPendingRefreshFixture(t)
	f.db.SetMaxOpenConns(1)
	seedAttentionBatch(t, f, 1)
	f.exec(t, `UPDATE curation_work_states SET status='unmatched'`)
	other := uuid.New()
	f.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'other-admin','test-only','admin')`, other)
	f.exec(t, `INSERT INTO steward_user_settings(user_id,model) VALUES($1,''),($2,'other-model')`, f.adminID, other)
	installAttentionCallLog(t, f.db)
	before, count := attentionProjection(t, f.db)
	if count == 0 {
		t.Fatal("合成发行应有待处理关注项")
	}
	var wantGeneration int64
	for _, step := range []struct {
		name, query string
		args        []any
		increment   bool
	}{
		{"实例模型", `UPDATE curation_settings SET model='explicit' WHERE id=1`, nil, true},
		{"启用者", `UPDATE curation_settings SET enabled_by=$1 WHERE id=1`, []any{f.adminID}, true},
		{"显式模型优先", `UPDATE steward_user_settings SET model='user-model' WHERE user_id=$1`, []any{f.adminID}, false},
		{"改用启用者模型", `UPDATE curation_settings SET model='' WHERE id=1`, nil, true},
		{"启用者模型", `UPDATE steward_user_settings SET model='user-model-2' WHERE user_id=$1`, []any{f.adminID}, true},
		{"其他用户的模型", `UPDATE steward_user_settings SET model='other-model-2' WHERE user_id=$1`, []any{other}, false},
		{"实例无关字段", `UPDATE curation_settings SET paused=true WHERE id=1`, nil, false},
		{"个人无关字段", `UPDATE steward_user_settings SET display_name='模型昵称' WHERE user_id=$1`, []any{f.adminID}, false},
		{"模型未变化", `UPDATE steward_user_settings SET model=model WHERE user_id=$1`, []any{f.adminID}, false},
	} {
		t.Run(step.name, func(t *testing.T) {
			f.exec(t, step.query, step.args...)
			if step.increment {
				wantGeneration++
			}
			var requested, processed int64
			var cursor *string
			requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT r.generation,p.generation,p.cursor_id
 FROM catalog_attention_refresh_requests r JOIN catalog_attention_refresh_progress p USING(id)`).Scan(&requested, &processed, &cursor))
			if requested != wantGeneration || processed != 0 || cursor != nil {
				t.Errorf("请求代次 %d、处理代次 %d、游标 %v，预期仅请求代次为 %d", requested, processed, cursor, wantGeneration)
			}
			attentionCallCount(t, f.db, 0, 0)
			if got, _ := attentionProjection(t, f.db); got != before {
				t.Error("设置写入同步改变了关注项")
			}
		})
	}
}

func TestPostgreSQLAttentionRefreshPages(t *testing.T) {
	for _, size := range []int{1200, 500, 0} {
		t.Run(fmt.Sprintf("%d张发行", size), func(t *testing.T) {
			f := newPendingRefreshFixture(t)
			f.db.SetMaxOpenConns(1)
			seedAttentionBatch(t, f, size)
			f.exec(t, `UPDATE curation_work_states SET status='unmatched'`)
			_, initialRows := attentionProjection(t, f.db)
			if size > 0 && initialRows == 0 {
				t.Fatal("合成发行应有待处理关注项")
			}
			installAttentionCallLog(t, f.db)

			next := func() bool {
				t.Helper()
				var didWork bool
				requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT catalog_refresh_attention_page()`).Scan(&didWork))
				return didWork
			}
			drain := func(wantSizes []int, wantRows int) {
				t.Helper()
				f.exec(t, "TRUNCATE attention_calls")
				var batchSizes []int
				for calls := 0; next(); calls++ {
					if calls > len(wantSizes) {
						t.Fatal("刷新代次未完成")
					}
					var size int
					requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT coalesce(sum(cardinality(ids)),0) FROM attention_calls`).Scan(&size))
					if size > 0 {
						batchSizes = append(batchSizes, size)
					}
					f.exec(t, "TRUNCATE attention_calls")
				}
				if !slices.Equal(batchSizes, wantSizes) {
					t.Errorf("后台刷新各页大小为 %v，期望 %v", batchSizes, wantSizes)
				}
				attentionCallCount(t, f.db, 0, 0)
				var complete bool
				requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT r.generation=p.generation AND p.cursor_id IS NULL
 FROM catalog_attention_refresh_requests r JOIN catalog_attention_refresh_progress p USING(id)`).Scan(&complete))
				if !complete {
					t.Error("代次结束后仍有未完成进度")
				}
				paged, gotRows := attentionProjection(t, f.db)
				if gotRows != wantRows {
					t.Errorf("分批刷新后有 %d 条关注项，期望 %d 条", gotRows, wantRows)
				}
				f.exec(t, `TRUNCATE catalog_attention_items`)
				f.exec(t, `SELECT catalog_refresh_attention(ARRAY(SELECT id FROM releases))`)
				if sync, _ := attentionProjection(t, f.db); paged != sync {
					t.Error("分批关注投影与全库刷新不同")
				}
			}
			f.exec(t, `UPDATE curation_settings SET model='synthetic' WHERE id=1`)
			var sizes []int
			for remaining := size; remaining > 0; remaining -= 500 {
				sizes = append(sizes, min(remaining, 500))
			}
			drain(sizes, 0)

			f.exec(t, `UPDATE curation_settings SET model='' WHERE id=1`)
			if size <= 500 {
				drain(sizes, initialRows)
				return
			}
			f.exec(t, "TRUNCATE attention_calls")
			firstPage := next()
			if !firstPage || !next() {
				t.Fatal("重新启用关注项后应处理前两页")
			}
			attentionCallCount(t, f.db, 2, 1000)
			var covered int
			requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT count(DISTINCT release_id) FROM catalog_attention_items`).Scan(&covered))
			if covered != 1000 {
				t.Fatalf("第二页后有 %d 张发行带关注项，期望 1000 张", covered)
			}
			f.exec(t, `UPDATE curation_settings SET model='synthetic-new' WHERE id=1`)
			f.exec(t, "TRUNCATE attention_calls")
			if !next() {
				t.Fatal("新代次应从首张发行开始")
			}
			var restarted bool
			requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT ids=ARRAY(SELECT id FROM releases ORDER BY id LIMIT 500) FROM attention_calls`).Scan(&restarted))
			if !restarted {
				t.Error("改设置后的首批编号与首 500 张发行不同")
			}
			requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT count(DISTINCT release_id) FROM catalog_attention_items`).Scan(&covered))
			if covered != 500 {
				t.Errorf("新代次处理首批后有 %d 张发行带关注项，期望 500 张", covered)
			}
			drain(sizes[1:], 0)
			f.exec(t, `UPDATE curation_settings SET model='' WHERE id=1`)
			drain(sizes, initialRows)
		})
	}
}
