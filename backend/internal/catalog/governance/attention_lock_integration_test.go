package governance

import "testing"

func TestPostgreSQLAttentionRefreshLockLimit(t *testing.T) {
	fixture := newPlacementFixture(t)
	const releaseCount = 3000
	fixture.exec(`WITH groups AS (
		INSERT INTO release_groups(id)
		SELECT gen_random_uuid() FROM generate_series(1,$2::int) RETURNING id
	)
	INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory)
	SELECT gen_random_uuid(),id,'批量合成发行','合成艺人',$1,id::text FROM groups`, fixture.rootID, releaseCount)

	ctx := t.Context()
	tx, err := fixture.database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT catalog_refresh_attention(ARRAY(SELECT id FROM releases))`); err != nil {
		t.Fatalf("在同一事务内刷新 %d 张发行：%v", releaseCount, err)
	}

	var lockCount int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pg_locks
		WHERE locktype='advisory' AND pid=pg_backend_pid() AND granted`).Scan(&lockCount); err != nil {
		t.Fatalf("查询刷新事务持有的咨询锁：%v", err)
	}
	if lockCount < 1 || lockCount > 1024 {
		t.Fatalf("刷新 %d 张发行持有 %d 把咨询锁，期望 1 至 1024 把", releaseCount, lockCount)
	}
	t.Logf("刷新 %d 张发行持有 %d 把咨询锁", releaseCount, lockCount)
}

func TestPostgreSQLAttentionRefreshWithDuplicateAndNullReleaseIDs(t *testing.T) {
	fixture := newPlacementFixture(t)
	release := fixture.release("合成发行")
	if _, err := fixture.database.ExecContext(t.Context(), `SELECT catalog_refresh_attention(ARRAY[$1::uuid,NULL,$1::uuid])`, release.releaseID); err != nil {
		t.Fatalf("刷新含重复发行与 NULL 的数组：%v", err)
	}
}
