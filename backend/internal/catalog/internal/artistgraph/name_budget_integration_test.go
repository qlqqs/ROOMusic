package artistgraph_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func TestPostgreSQLArtistGraphAlbumArtistNameBudget(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
	}{
		{"超过上限", 150},
		{"恰好达到上限", 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			names, raw := nameBudgetInput(t, tc.count)
			f := newGraphReviewFixture(t)
			f.track("合成曲目艺人", "present")
			f.exec(`UPDATE releases SET album_artist=$2 WHERE id=$1`, f.release, raw)
			if err := artistgraph.Refresh(f.ctx, f.tx, []string{f.release}); err != nil {
				t.Fatalf("刷新专辑艺人署名失败：%v", err)
			}
			assertNameBudgetCredits(t, f, `SELECT n.spelling,c.position
 FROM artist_credits c JOIN artist_names n ON n.id=c.name_id
 WHERE c.release_id=$1 AND c.role='album_artist' AND c.layer='scan' ORDER BY c.position`, f.release, names[:100])
		})
	}
}

func TestPostgreSQLArtistGraphPerformerNameBudget(t *testing.T) {
	names, raw := nameBudgetInput(t, 120)
	f := newGraphReviewFixture(t)
	track := f.track("合成曲目艺人", "present")
	f.exec(`INSERT INTO track_credits(track_id,role,name,position)
 SELECT $1,'performer',name,position FROM unnest($2::text[]) WITH ORDINALITY AS v(name,position)`, track, names)
	f.exec(`INSERT INTO artist_tag_evidence(track_id,role,tag_key,occurrence_index,raw_value,source_kind)
 VALUES($1,'performer','PERFORMER',0,$2,'flac')`, track, raw)
	if err := artistgraph.Refresh(f.ctx, f.tx, []string{f.release}); err != nil {
		t.Fatalf("刷新演奏者署名失败：%v", err)
	}
	assertNameBudgetCredits(t, f, `SELECT n.spelling,c.position
 FROM artist_credits c JOIN artist_names n ON n.id=c.name_id
 WHERE c.track_id=$1 AND c.role='performer' AND c.layer='scan' ORDER BY c.position`, track, names[:100])
}

func nameBudgetInput(t *testing.T, count int) ([]string, string) {
	t.Helper()
	names := make([]string, count)
	// 使用降序编号，便于识别按艺名排序后截断的情况。
	for i := range names {
		names[i] = fmt.Sprintf("合成艺人%03d", count-i)
	}
	raw := strings.Join(names, " / ")
	if got := metadata.CanonicalArtistNames(raw); !slices.Equal(got, names) {
		t.Fatalf("合成艺人名单拆分结果与输入不符，得到 %d 个名字，期望 %d 个", len(got), len(names))
	}
	return names, raw
}

func assertNameBudgetCredits(t *testing.T, f *graphReviewFixture, query, subject string, want []string) {
	t.Helper()
	rows, err := f.tx.QueryContext(f.ctx, query, subject)
	if err != nil {
		t.Fatalf("查询扫描层署名失败：%v", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		var position int
		if err := rows.Scan(&name, &position); err != nil {
			t.Fatalf("读取扫描层署名失败：%v", err)
		}
		names = append(names, name)
		if position != len(names) {
			t.Fatalf("署名 %q 的位置为 %d，期望 %d", name, position, len(names))
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("读取扫描层署名失败：%v", err)
	}
	if len(names) != len(want) {
		t.Fatalf("扫描层署名有 %d 条，期望 %d 条", len(names), len(want))
	}
	for i, name := range names {
		if name != want[i] {
			t.Fatalf("第 %d 条署名为 %q，期望 %q", i+1, name, want[i])
		}
	}
}
