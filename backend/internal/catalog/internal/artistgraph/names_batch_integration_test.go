package artistgraph_test

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistnames"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLArtistGraphKnownNamesMatchesSingleLookups(t *testing.T) {
	f := newGraphReviewFixture(t)
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	const (
		current = "Batch Artist"
		sameKey = "Ｂａｔｃｈ Ａｒｔｉｓｔ"
		legacy  = "Legacy/Artist"
		variant = "Duo/Pair"
		long    = "One/Two/Three/Four"
		unknown = "Unknown Artist"
	)
	if textnorm.Text(current) != textnorm.Text(sameKey) || artistnames.PunctuationSpaceVariants(textnorm.Text(long)) != nil {
		t.Fatal("夹具应包含同键原文和超过标点变体枚举上限的名字")
	}
	for _, key := range []struct {
		value   string
		version int
	}{
		{textnorm.Text(current), textnorm.Version},
		{"legacy / artist", 1},
	} {
		id := uuid.New()
		f.exec(`INSERT INTO artists(id,initial_name) VALUES($1::uuid,$2)`, id, key.value)
		f.exec(`INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
			VALUES($1::uuid,$2,$3,sha256(convert_to($3,'UTF8')),$4::uuid)`, uuid.New(), key.version, key.value, id)
	}
	// 两个变体仅由搜索投影命中，长名字需要经过按去空格值筛选的分支。
	for _, spelling := range []string{"Duo / Pair", "One / Two / Three / Four"} {
		id := uuid.New()
		f.exec(`INSERT INTO artists(id,initial_name) VALUES($1::uuid,$2)`, id, spelling)
		f.exec(`INSERT INTO artist_search_names(artist_id,original_value,normalized_value,normalization_version,projection_generation,short_grams)
			VALUES($1::uuid,$2,lower($2),$3,1,ARRAY[]::text[])`, id, spelling, textnorm.Version)
	}

	names := []string{sameKey, unknown, legacy, current, variant, long}
	for _, publishedVersion := range []int{1, textnorm.Version} {
		f.exec(`UPDATE catalog_projection_state SET published_textnorm_version=$1 WHERE capability='artists'`, publishedVersion)
		want := map[string]bool{sameKey: true, current: true, variant: true, long: true}
		if publishedVersion == 1 {
			want[legacy] = true
		}
		got, err := artistgraph.KnownNames(f.ctx, f.tx, names)
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("发布版本 %d 的批量命中 = %v，期望 %v，错误 %v", publishedVersion, got, want, err)
		}
		for _, name := range names {
			known, err := artistgraph.KnownNames(f.ctx, f.tx, []string{name})
			if err != nil || known[name] != got[name] {
				t.Errorf("发布版本 %d 中 %q 的单名命中 = %t，批量命中 = %t，错误 %v", publishedVersion, name, known[name], got[name], err)
			}
		}
	}
	if got, err := artistgraph.KnownNames(f.ctx, f.tx, nil); err != nil || len(got) != 0 {
		t.Fatalf("空输入的批量命中 = %v，错误 %v", got, err)
	}
}

func TestPostgreSQLArtistGraphNamesBatchExistingAndNew(t *testing.T) {
	f := newGraphReviewFixture(t)
	// 超过一批的已知名字，外加同键新写法和真正的新身份；未命中项不能被批量读取丢掉。
	f.exec(`INSERT INTO artists(id,initial_name) SELECT md5('batch-artist:'||i)::uuid,'Batch '||lpad(i::text,3,'0') FROM generate_series(1,300) i`)
	f.exec(`INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
 SELECT md5('batch-key:'||i)::uuid,1,'batch '||lpad(i::text,3,'0'),sha256(convert_to('batch '||lpad(i::text,3,'0'),'UTF8')),md5('batch-artist:'||i)::uuid FROM generate_series(1,300) i`)
	f.exec(`INSERT INTO artist_names(id,key_id,spelling,spelling_hash,origin)
 SELECT md5('batch-name:'||i)::uuid,md5('batch-key:'||i)::uuid,'Batch '||lpad(i::text,3,'0'),sha256(convert_to('Batch '||lpad(i::text,3,'0'),'UTF8')),'seed' FROM generate_series(1,300) i`)
	for batch := 0; batch < 3; batch++ {
		names := []string{}
		for i := batch*100 + 1; i <= (batch+1)*100; i++ {
			names = append(names, fmt.Sprintf("Batch %03d", i))
		}
		f.track(strings.Join(names, " / "), "present")
	}
	track := f.track("Batch 001 / Ｂａｔｃｈ ００１ / 首次出现", "present")
	before := f.count(`SELECT count(*) FROM artists`)
	f.refresh()
	if n := f.count(`SELECT count(*) FROM artists`); n != before+1 {
		t.Fatalf("预取未复用已有身份/同键默认路由：%d，预期 %d", n, before+1)
	}
	if n := f.count(`SELECT count(*) FROM artist_effective_credits WHERE role='track_artist'`); n != 303 {
		t.Fatalf("跨批已有或未命中名字丢失：%d", n)
	}
	if n := f.count(`SELECT count(DISTINCT artist_id) FROM artist_effective_credits WHERE track_id=$1::uuid`, track); n != 2 {
		t.Fatalf("同键不同写法未共用身份：%d", n)
	}
	if n := f.count(`SELECT count(*) FROM artist_names WHERE origin='seed' AND spelling LIKE 'Batch %'`); n != 300 {
		t.Fatalf("预取改写种子来源：%d", n)
	}
	if n := f.count(`SELECT count(*) FROM artist_profiles WHERE applied_generation=1`); n != 301 {
		t.Fatalf("新身份或已有身份派生缺失：%d", n)
	}
	if err := f.tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.db.QueryRowContext(f.ctx, `SELECT count(*) FROM artists WHERE initial_name='首次出现'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("事务回滚残留新身份：%d %v", count, err)
	}
}

func TestPostgreSQLArtistGraphNamesBatchChecksFullHashes(t *testing.T) {
	for _, tc := range []struct{ name, corrupt, want string }{
		{"规范化键", `UPDATE artist_name_keys SET normalized_key='不同规范化键' WHERE normalized_key='已有姓名'`, "artist name hash collision"},
		{"原文", `UPDATE artist_names SET spelling='不同原文' WHERE spelling='已有姓名'`, "artist spelling hash collision"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGraphReviewFixture(t)
			f.track("已有姓名", "present")
			f.refresh()
			before := f.count(`SELECT count(*) FROM artist_credits`)
			f.exec(tc.corrupt)
			if err := artistgraph.Refresh(f.ctx, f.tx, []string{f.release}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("批量命中未核对全文：%v", err)
			}
			if n := f.count(`SELECT count(*) FROM artist_credits`); n != before {
				t.Fatalf("失败刷新改写事实：%d", n)
			}
		})
	}
}
