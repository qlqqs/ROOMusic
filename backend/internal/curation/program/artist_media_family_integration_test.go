package program

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 两次走同一业务读取；对照组只将范围化家族 CTE 换成全库构造。
type fullArtistFamilyReader struct {
	catalog.Queryer
}

func (r fullArtistFamilyReader) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	scoped := catalog.ArtistMediaFamilyForIDsCTE("SELECT canonical_id FROM page")
	return r.Queryer.QueryContext(ctx, strings.ReplaceAll(query, scoped, catalog.ArtistMediaFamilyCTE), args...)
}

func TestPostgreSQLArtistMediaFamilyScopedReads(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	a, b, c, other := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	ids := []string{a, b, c, other}
	f.exec(t, `INSERT INTO artists(id,initial_name) SELECT id,'合成'||n FROM unnest($1::uuid[]) WITH ORDINALITY s(id,n)`, ids)
	f.exec(t, `INSERT INTO artist_profiles(artist_id,auto_display_name,effective_display_name,sort_key,initial_group,version)
		SELECT id,initial_name,initial_name,initial_name,'#',1 FROM artists WHERE id=ANY($1::uuid[])`, ids)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	f.exec(t, `UPDATE catalog_projection_state SET status='ready',manifest_sealed=true,published_generation=target_generation WHERE capability='artists'`)
	// A 并入 B，再把 B 并入 C。第二次治理会将两个旧编号都指向 C，保留各次合并记录。
	for i, pair := range [][2]string{{a, b}, {b, c}} {
		op := uuid.New()
		f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,created_at)
			VALUES($1,$2,'artist_merge','artist',$3,gen_random_uuid(),'merge',1,2,'{}','{}',jsonb_build_object('source',jsonb_build_object('id',$4::uuid)),'fixture',now()-($5::int * interval '1 day'))`, op, f.adminID, pair[1], pair[0], 2-i)
		f.exec(t, `INSERT INTO operations_artist_targets(operation_id,artist_id) VALUES ($1,$2),($1,$3)`, op, pair[0], pair[1])
		f.exec(t, `UPDATE artist_overrides SET redirect_artist_id=$2,redirect_operation_id=$3 WHERE redirect_artist_id=$1`, pair[0], pair[1], op)
		f.exec(t, `INSERT INTO artist_overrides(artist_id,redirect_artist_id,redirect_operation_id) VALUES($1,$2,$3)`, pair[0], pair[1], op)
		f.exec(t, `INSERT INTO artist_external_artworks(artist_id,storage_key,mime,width,height,source,source_url,operation_id)
			VALUES($1,$1::uuid::text,'image/png',1,1,'fanarttv','https://example.invalid/art',$2)`, pair[0], op)
	}
	full := fullArtistFamilyReader{f.db}
	for _, batch := range [][]string{ids, {a, b}, {c, other}} {
		page, err := artistMediaPage(ctx, f.db, "SELECT unnest($1::uuid[])", batch)
		requirePendingRefreshOK(t, err)
		ref, err := artistMediaPage(ctx, full, "SELECT unnest($1::uuid[])", batch)
		requirePendingRefreshOK(t, err)
		if len(page) != len(batch) || !reflect.DeepEqual(page, ref) {
			t.Fatalf("范围页与全库页不同：%+v / %+v", page, ref)
		}
		for _, e := range page {
			rank := 0
			if e.ID == c {
				rank = catalog.ArtistMediaLicensedRank
			}
			if e.ImageRank != rank {
				t.Errorf("艺人 %s 图片层级 %d，期望 %d", e.ID, e.ImageRank, rank)
			}
		}
		got, err := catalog.NewStore(f.db).LoadArtistSummaries(ctx, batch)
		requirePendingRefreshOK(t, err)
		want, err := catalog.NewStore(full).LoadArtistSummaries(ctx, batch)
		requirePendingRefreshOK(t, err)
		if !reflect.DeepEqual(got, want) || got[c].Image == nil || *got[c].Image != b {
			t.Fatalf("摘要未按两次合并时间选取最终身份的图片：%+v / %+v", got, want)
		}
	}
}
