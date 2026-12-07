package fieldlayers

import (
	"maps"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLFieldLayersRefreshReleasesWithMovedTrack(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "field_refresh_moved_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	refreshedRelease, oldRelease, group := uuid.New(), uuid.New(), uuid.New()
	refreshedMedium, oldMedium, root := uuid.New(), uuid.New(), uuid.New()
	refreshedTrack, movedTrack, retainedTrack := uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'disabled',1)`, root, t.TempDir())
	exec(`INSERT INTO release_groups(id) VALUES($1)`, group)
	exec(`INSERT INTO releases(id,group_id,title,artist) VALUES
		($1,$3,'新发行标题','合成艺人'),($2,$3,'批次外发行','合成艺人')`, refreshedRelease, oldRelease, group)
	exec(`INSERT INTO media(id,release_id,position) VALUES
		($1,$2,1),($3,$4,1)`, refreshedMedium, refreshedRelease, oldMedium, oldRelease)
	exec(`INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at) VALUES
		($1,$4,1,'新曲目标题','合成艺人',$6,'refreshed.flac','present',now()),
		($2,$5,2,'移入曲目','合成艺人',$6,'moved.flac','present',now()),
		($3,$5,1,'留在批次外的曲目','合成艺人',$6,'retained.flac','present',now())`,
		refreshedTrack, movedTrack, retainedTrack, refreshedMedium, oldMedium, root)

	// 原字段层使用旧标题。移动曲目后，其层行仍指向原发行。
	exec(`INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown) VALUES
		($1,NULL,'title','scan','',1,'"旧发行标题"',true,true),
		($1,$3,'title','scan','',1,'"旧曲目标题"',true,true),
		($2,$4,'title','scan','',1,'"移动前的曲目标题"',true,true),
		($2,NULL,'title','scan','',1,'"保留的发行层"',true,true),
		($2,$5,'title','scan','',1,'"保留的曲目层"',true,true)`,
		refreshedRelease, oldRelease, refreshedTrack, movedTrack, retainedTrack)
	exec(`UPDATE tracks SET medium_id=$1 WHERE id=$2`, refreshedMedium, movedTrack)

	if err := RefreshReleases(ctx, tx, []string{refreshedRelease}); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT release_id::text, coalesce(track_id::text,''), value #>> '{}', shown
		FROM catalog_field_layers WHERE field='title'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type target struct{ release, track string }
	got := map[target]string{}
	for rows.Next() {
		var key target
		var title string
		var shown bool
		if err := rows.Scan(&key.release, &key.track, &title, &shown); err != nil {
			t.Fatal(err)
		}
		if _, exists := got[key]; exists || !shown {
			t.Errorf("发行 %s 曲目 %s 意外出现重复或隐藏的标题层 %q", key.release, key.track, title)
		}
		got[key] = title
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := map[target]string{
		{refreshedRelease, ""}:             "新发行标题",
		{refreshedRelease, refreshedTrack}: "新曲目标题",
		{refreshedRelease, movedTrack}:     "移入曲目",
		{oldRelease, ""}:                   "保留的发行层",
		{oldRelease, retainedTrack}:        "保留的曲目层",
	}
	if !maps.Equal(got, want) {
		t.Errorf("重算后标题层行集合为 %v，期望 %v", got, want)
	}
}
