package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// legacyReadArtistCandidateQueue 是计数改为缓存之前（提交 12bcf97c 的父提交）的读取，三个计数每次现算。
func legacyReadArtistCandidateQueue(ctx context.Context, db *sql.DB, kind string, ignored bool, page, size int) (ArtistCandidateQueue, error) {
	result := ArtistCandidateQueue{Pagination: catalog.ArtistPagination{Page: page, PageSize: size}}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, sameExternalPairsSQL+" SELECT count(*) FROM pairs").Scan(&result.Summary.SameExternal); err != nil {
		return result, err
	}
	if err := tx.QueryRowContext(ctx, identityCandidatesSQL+" SELECT count(*) FROM candidates").Scan(&result.Summary.Identity); err != nil {
		return result, err
	}
	if kind != "name" || ignored {
		if err := tx.QueryRowContext(ctx, artistCandidatesGroupedSQL+" SELECT count(*) FROM grouped").Scan(&result.Summary.Name); err != nil {
			return result, err
		}
	}
	switch kind {
	case "name":
		names := catalog.ArtistPage[ArtistCandidate]{Items: []ArtistCandidate{}, Pagination: result.Pagination}
		if err := readNameCandidates(ctx, tx, &names, ignored); err != nil {
			return result, err
		}
		result.Pagination = names.Pagination
		result.Items = names.Items
		if !ignored {
			result.Summary.Name = names.Pagination.Total
		}
	case "same_external":
		result.Pagination.Total = result.Summary.SameExternal
		result.Items, err = readSameExternal(ctx, tx, page, size)
	case "identity":
		result.Pagination.Total = result.Summary.Identity
		result.Items, err = readIdentityCandidates(ctx, tx, page, size)
	}
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

// readVersions 是计数的键用到的四个域的修订号。
func (f *artistFixture) readVersions() (versions [4]int64) {
	f.t.Helper()
	if err := f.database.QueryRow(`SELECT catalog,indexes,merge_inputs,inbox FROM catalog_read_versions WHERE id`).
		Scan(&versions[0], &versions[1], &versions[2], &versions[3]); err != nil {
		f.t.Fatal(err)
	}
	return versions
}

// 每一步写入之后各列表、各页都与现算的旧写法相同；两次写入之间不论读多少页，三个计数各只算一次。
func TestPostgreSQLArtistCandidateCountsFollowRevisions(t *testing.T) {
	f := newCandidateFixture(t, 2)
	database, tracer := f.traced()
	store := NewStore(database)
	counted := func() [3]int {
		return [3]int{len(tracer.matching(artistCandidatesGroupedSQL + " SELECT count(*) FROM grouped")),
			len(tracer.matching(sameExternalPairsSQL + " SELECT count(*) FROM pairs")),
			len(tracer.matching(identityCandidatesSQL + " SELECT count(*) FROM candidates"))}
	}
	reads := 0
	check := func(step string, want ArtistCandidateCounts, wantIgnored int64) {
		t.Helper()
		reads++
		for _, list := range []struct {
			kind    string
			ignored bool
			total   int64
		}{{"name", false, want.Name}, {"name", true, wantIgnored}, {"same_external", false, want.SameExternal}, {"identity", false, want.Identity}} {
			for _, window := range [][2]int{{1, 50}, {1, 1}, {2, 1}, {9, 50}} {
				label := fmt.Sprintf("%s，%s（忽略 %v）第 %d 页每页 %d 条", step, list.kind, list.ignored, window[0], window[1])
				got, err := store.ReadArtistCandidateQueue(t.Context(), list.kind, list.ignored, window[0], window[1])
				if err != nil {
					t.Fatalf("%s：%v", label, err)
				}
				legacy, err := legacyReadArtistCandidateQueue(t.Context(), f.database, list.kind, list.ignored, window[0], window[1])
				if err != nil {
					t.Fatalf("%s，旧写法：%v", label, err)
				}
				if got.Summary != want || got.Pagination.Total != list.total {
					t.Fatalf("%s：计数 %+v、总数 %d，期望 %+v、%d", label, got.Summary, got.Pagination.Total, want, list.total)
				}
				now, _ := json.Marshal(got)
				old, _ := json.Marshal(legacy)
				if string(now) != string(old) {
					t.Fatalf("%s 与旧写法不同：\n现 %s\n旧 %s", label, now, old)
				}
			}
		}
		if got := counted(); got != [3]int{reads, reads, reads} {
			t.Errorf("%s：三个计数累计各算了 %v 次，期望各 %d 次", step, got, reads)
		}
	}
	// 计数只随一个域变化时，其余三个域的修订号不动，漏掉任何一个域都会读到旧计数。
	const catalogDomain, indexesDomain, mergeDomain, inboxDomain = 0, 1, 2, 3
	onlyMoves := func(step string, domain int, write func()) {
		t.Helper()
		before := f.readVersions()
		write()
		after := f.readVersions()
		for i := range after {
			if moved := after[i] != before[i]; moved != (i == domain) {
				t.Fatalf("%s：修订号从 %v 变为 %v，期望只推进第 %d 个", step, before, after, domain)
			}
		}
	}

	want := ArtistCandidateCounts{Name: 3}
	check("初始", want, 0)

	left, right := f.nameArtist("甲0"), f.nameArtist("甲1")
	onlyMoves("外部对应", indexesDomain, func() {
		tx, err := f.database.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		for _, artist := range []string{left, right} {
			if _, err := tx.Exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence) VALUES($1,'musicbrainz','artist',$2,'10000000-0000-4000-8000-000000000001','artist_manual','certain')`, uuid.New(), artist); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	})
	want.SameExternal = 1
	check("两位艺人有相同的外部对应", want, 0)

	onlyMoves("待定项", inboxDomain, func() {
		f.exec(`INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,rule_version,input_digest,evidence,shelved_reason,shelved_reason_en)
 VALUES($1,'release',$2,'verify_artist_credit','shelved',1,'fixture',jsonb_build_object('local',jsonb_build_object('artist_id',$3::text)),'合成理由','synthetic reason')`, uuid.New(), f.releases[0].releaseID, left)
	})
	want.Identity = 1
	check("搁置一条署名核对", want, 0)

	onlyMoves("抑制标记", mergeDomain, func() { f.suppressMerge(left, right) })
	want.SameExternal = 0
	check("抑制同一外部艺人", want, 0)

	onlyMoves("曲目缺失", catalogDomain, func() { f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, f.tracks[1]) })
	want.Name = 2
	check("一张发行的曲目缺失", want, 0)

	// 忽略表不在修订号清单里，靠同事务写入的操作记录换键。
	page, err := store.ReadArtistCandidateQueue(t.Context(), "name", false, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	candidate := page.Items.([]ArtistCandidate)[0]
	f.setCandidateIgnored(candidate, true)
	want.Name = 1
	check("忽略一个名字候选", want, 1)
	f.setCandidateIgnored(candidate, false)
	want.Name = 2
	check("恢复这个候选", want, 0)
}

// 两个 Store 各有自己的计数：键相同、内容不同时互不影响。
func TestPostgreSQLArtistCandidateCountsBelongToTheirStore(t *testing.T) {
	var keys [2]string
	var stores [2]*Store
	for i := range stores {
		f := newCandidateFixture(t, i+1)
		// 两个库的修订号对齐，让两边的键相同。
		f.exec(`INSERT INTO catalog_read_revisions(domain,revision) OVERRIDING SYSTEM VALUE SELECT domain,1000000 FROM unnest(ARRAY['catalog','indexes','merge','inbox']) domain`)
		if err := f.database.QueryRow(artistCandidateCountsKeySQL).Scan(&keys[i]); err != nil {
			t.Fatal(err)
		}
		stores[i] = NewStore(f.database)
	}
	if keys[0] != keys[1] {
		t.Fatalf("两个库的键为 %q 与 %q，样本应相同", keys[0], keys[1])
	}
	for range 2 {
		for i, store := range stores {
			page, err := store.ReadArtistCandidateQueue(t.Context(), "identity", false, 1, 50)
			if err != nil || page.Summary.Name != int64(i+2) {
				t.Errorf("第 %d 个库的名字候选 %d 个，期望 %d 个，错误 %v", i+1, page.Summary.Name, i+2, err)
			}
		}
	}
}
