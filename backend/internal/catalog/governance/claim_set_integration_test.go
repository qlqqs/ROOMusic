package governance

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// requireLegacyClaims 核对单张提示、批量提示与列表（总数、次序、分页、条目）与改前逐张判断全部发行的结果相同。
func (sample *ClaimSample) requireLegacyClaims(step string, store *Store) {
	t := sample.t
	t.Helper()
	ctx := t.Context()
	for name, id := range sample.Targets {
		want, err := legacyClaimHints(ctx, sample.database, id)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := store.LoadClaimHints(ctx, id); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s：%s 的提示 = %+v，错误 %v，期望 %+v", step, name, got, err, want)
		}
	}
	for name, id := range map[string]string{"不可见": sample.Hidden, "不存在": sample.Unknown} {
		if _, err := store.LoadClaimHints(ctx, id); !errors.Is(err, catalog.ErrReleaseNotFound) {
			t.Errorf("%s：%s的发行得到 %v，期望 ErrReleaseNotFound", step, name, err)
		}
	}

	ids := sample.TargetIDs()
	set, err := store.ClaimSet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.LoadClaimHintsBatch(ctx, set, append(ids, ids[2])); err != nil || !reflect.DeepEqual(got, sample.LegacyHints(ids)) {
		t.Errorf("%s：批量提示 = %+v，错误 %v，期望 %+v", step, got, err, sample.LegacyHints(ids))
	}

	for _, size := range []int{7, 100} {
		for page := 1; ; page++ {
			params := ClaimListParams{Page: page, PageSize: size}
			want, err := legacyListClaims(ctx, store, sample.database, params)
			if err != nil {
				t.Fatal(err)
			}
			got, err := store.ListClaims(ctx, params)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s：每页 %d 的第 %d 页 = %v（共 %d），错误 %v，期望 %v（共 %d）", step, size, page, claimIDs(got), got.Total, err, claimIDs(want), want.Total)
			}
			// 最后一页之后的空页也要一致。
			if len(want.Items) == 0 {
				break
			}
		}
	}
}

func TestPostgreSQLClaimSetMatchesWholeLibraryQueries(t *testing.T) {
	sample := NewClaimSample(t)
	store, statements := sample.tracedClaims()

	// 样本本身要覆盖到各种命中方式，否则下面的对照没有意义。
	hints := sample.LegacyHints(sample.TargetIDs())
	for name, want := range map[string]int{"目录和路径": 3, "另一扫描目录": 3, "只有路径": 3, "别的扫描目录里的同名路径": 0,
		"扫描目录的根": 1, "没有位置": 0, "两个以内": 2, "路径只对上缺失曲目": 0} {
		if got := hints[sample.Targets[name]]; len(got) != want {
			t.Errorf("%s 有 %d 条提示，期望 %d 条：%+v", name, len(got), want, got)
		}
	}
	page, err := legacyListClaims(t.Context(), store, sample.database, ClaimListParams{Page: 1, PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	want := make([]string, len(sample.claimable))
	for i, release := range sample.claimable {
		want[i] = release.releaseID
	}
	got := claimIDs(page)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("样本里待认领的有 %d 个，期望 %d 个", len(got), len(want))
	}

	statements.Take()
	sample.requireLegacyClaims("首次读取", store)

	// 以下改动只让旧版本离开集合。集合没有重建，靠读时复核与改前保持一致。
	leaving := sample.claimable
	sample.exec(`UPDATE tracks SET source_status='present' WHERE medium_id=$1::uuid`, leaving[1].mediumID)
	sample.exec(`DELETE FROM release_corrections WHERE release_id=$1::uuid`, leaving[21].releaseID)
	sample.exec(`DELETE FROM external_links WHERE object_id=$1::uuid`, leaving[12].releaseID)
	sample.exec(`INSERT INTO release_merges(source_release_id,target_release_id,operation_id) VALUES($1,$2,$3)`,
		leaving[17].releaseID, sample.Targets["两个以内"], sample.operation(leaving[17].releaseID))
	claimed := sample.ClaimFirstHint()
	testsupport.RefreshFieldLayers(t, sample.database)
	sample.requireLegacyClaims("处理几个之后", store)
	after, err := store.ListClaims(t.Context(), ClaimListParams{Page: 1, PageSize: 100})
	if err != nil || after.Total != int64(len(want)-5) || slices.Contains(claimIDs(after), claimed) {
		t.Errorf("处理五个之后还有 %d 个，错误 %v，期望 %d 个且不含 %s", after.Total, err, len(want)-5, claimed)
	}
	if checks := statements.WholeLibraryChecks(); checks != 1 {
		t.Errorf("对全部发行判断了 %d 次，期望只有首次构建的一次", checks)
	}
}

// 认领之后不等重建，提示与列表立即不再有这个旧版本；重建前撤销则恢复。
func TestPostgreSQLClaimedReleaseLeavesHintsAndListImmediately(t *testing.T) {
	scenario := newClaimScenario(t)
	fixture := scenario.fixture
	fixture.exec(`UPDATE releases SET relative_directory='album' WHERE id=ANY($1::uuid[])`, []string{scenario.source.releaseID, scenario.target.releaseID})
	store, statements := fixture.tracedClaims()
	read := func(step string, want ...string) {
		t.Helper()
		hints, err := store.LoadClaimHints(t.Context(), scenario.target.releaseID)
		if err != nil {
			t.Fatal(err)
		}
		hinted := make([]string, len(hints))
		for i, hint := range hints {
			hinted[i] = hint.ID
		}
		page, err := store.ListClaims(t.Context(), ClaimListParams{Page: 1, PageSize: 10})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(hinted, want) || !slices.Equal(claimIDs(page), want) || page.Total != int64(len(want)) {
			t.Errorf("%s：提示 %v，列表 %v（共 %d），期望 %v", step, hinted, claimIDs(page), page.Total, want)
		}
	}
	read("认领之前", scenario.source.releaseID)
	_, claim := scenario.mustClaim(t)
	read("认领之后")
	scenario.mustRevertClaim(t, claim.OperationID)
	read("撤销之后", scenario.source.releaseID)
	if checks := statements.WholeLibraryChecks(); checks != 1 {
		t.Errorf("对全部发行判断了 %d 次，期望只有首次构建的一次", checks)
	}
}

// 缓存就绪之后，提示只读修订号、目标、路径与命中项，列表只复核集合，都不再判断全部发行。
func TestPostgreSQLCachedClaimReadsSkipWholeLibraryCheck(t *testing.T) {
	sample := NewClaimSample(t)
	store, statements := sample.tracedClaims()
	hints := func(name string) []string {
		t.Helper()
		if _, err := store.LoadClaimHints(t.Context(), sample.Targets[name]); err != nil {
			t.Fatal(err)
		}
		return statements.Take()
	}
	if first := hints("目录和路径"); !slices.Contains(first, claimSQLWhole) {
		t.Fatalf("首次读取的语句 = %v，应有一次%s", first, claimSQLWhole)
	}
	hit := []string{claimSQLTargets, claimSQLRevision, claimSQLPaths, claimSQLConfirm}
	if got := hints("目录和路径"); !slices.Equal(got, hit) {
		t.Errorf("有命中的提示执行了 %v，期望 %v", got, hit)
	}
	if got := hints("没有位置"); !slices.Equal(got, hit[:3]) {
		t.Errorf("没有命中的提示执行了 %v，期望 %v", got, hit[:3])
	}

	set, err := store.ClaimSet(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadClaimHintsBatch(t.Context(), set, sample.TargetIDs()); err != nil {
		t.Fatal(err)
	}
	if got, want := statements.Take(), []string{claimSQLRevision, claimSQLTargets, claimSQLPaths, claimSQLConfirm}; !slices.Equal(got, want) {
		t.Errorf("批量提示执行了 %v，期望 %v", got, want)
	}

	if _, err := store.ListClaims(t.Context(), ClaimListParams{Page: 1, PageSize: 7}); err != nil {
		t.Fatal(err)
	}
	if got, want := statements.Take(), []string{claimSQLRevision, claimSQLConfirm}; len(got) < 2 || !slices.Equal(got[:2], want) || slices.Contains(got, claimSQLWhole) {
		t.Errorf("列表执行了 %v，期望先是 %v，之后不判断全部发行", got, want)
	}

	// 修订号变了、还没到重建间隔：沿用旧集合，请求里也不判断全部发行。
	added := sample.hiddenRelease("新出现的旧版本")
	sample.claimReview(added.releaseID, "grouping", sample.operation(added.releaseID))
	if got := hints("目录和路径"); !slices.Equal(got, hit) {
		t.Errorf("修订号变化后的提示执行了 %v，期望 %v", got, hit)
	}
	page, err := store.ListClaims(t.Context(), ClaimListParams{Page: 1, PageSize: 100})
	if err != nil || page.Total != int64(len(sample.claimable)) || slices.Contains(claimIDs(page), added.releaseID) {
		t.Errorf("间隔之内列表共 %d 个，错误 %v，期望仍是 %d 个", page.Total, err, len(sample.claimable))
	}
	if checks := statements.WholeLibraryChecks(); checks != 0 {
		t.Errorf("间隔之内对全部发行判断了 %d 次", checks)
	}
}

// 一个发行因任一原因变成待认领，都推进集合的修订号，过了重建间隔就出现。
func TestPostgreSQLNewClaimAppearsAfterRebuild(t *testing.T) {
	f := newCorrectionFixture(t)
	f.rebuildClaimsPromptly()
	target := f.visibleRelease("新版本")
	revisions := func() [4]int64 {
		t.Helper()
		var r [4]int64
		if err := f.database.QueryRow(`SELECT catalog,indexes,merge_inputs,inbox FROM catalog_read_versions WHERE id`).Scan(&r[0], &r[1], &r[2], &r[3]); err != nil {
			t.Fatal(err)
		}
		return r
	}
	type step struct {
		name string
		// domain 是这一步推进的读取修订号域；only 表示没有推进别的域。
		domain int
		only   bool
		run    func(release placementRelease, track, operation string)
	}
	const catalogDomain, indexesDomain, mergeDomain, inboxDomain = 0, 1, 2, 3
	domains := map[string]int{"发行修正": mergeDomain, "同组的别的发行": catalogDomain, "默认版本": catalogDomain, "核对": inboxDomain,
		"曲目修正": mergeDomain, "人工对应": indexesDomain, "不再提出": mergeDomain}
	var steps []step
	for _, name := range claimHoldNames {
		steps = append(steps, step{name: name, domain: domains[name], only: true, run: func(release placementRelease, track, operation string) {
			f.holdClaim(name, release, track, target.releaseID, operation)
		}})
	}
	steps = append(steps,
		step{name: "文件不见了", domain: catalogDomain, only: true, run: func(release placementRelease, _, _ string) {
			f.exec(`UPDATE tracks SET source_status='missing' WHERE medium_id=$1::uuid`, release.mediumID)
		}},
		step{name: "撤销并入", domain: mergeDomain, only: true, run: func(release placementRelease, _, _ string) {
			f.exec(`DELETE FROM release_merges WHERE source_release_id=$1::uuid`, release.releaseID)
		}})
	for index, step := range steps {
		release := f.release("旧版本 " + step.name)
		status := "missing"
		if step.name == "文件不见了" {
			status = "present"
		}
		track := f.track(release, step.name, status, 100)
		operation := f.operation(release.releaseID)
		switch step.name {
		case "文件不见了":
			f.claimReview(release.releaseID, "grouping", operation)
		case "撤销并入":
			f.claimReview(release.releaseID, "grouping", operation)
			f.exec(`INSERT INTO release_merges(source_release_id,target_release_id,operation_id) VALUES($1,$2,$3)`, release.releaseID, target.releaseID, operation)
		}
		if page := f.listClaims(1, 100); page.Total != int64(index) || slices.Contains(claimIDs(page), release.releaseID) {
			t.Fatalf("%s 之前的列表 = %v（共 %d），期望 %d 个", step.name, claimIDs(page), page.Total, index)
		}
		before := revisions()
		step.run(release, track, operation)
		after := revisions()
		for domain := range before {
			if changed := after[domain] != before[domain]; changed != (domain == step.domain) && (domain == step.domain || step.only) {
				t.Errorf("%s 前后的修订号 %v → %v，期望只推进第 %d 个", step.name, before, after, step.domain+1)
			}
		}
		if page := f.listClaims(1, 100); page.Total != int64(index+1) || !slices.Contains(claimIDs(page), release.releaseID) {
			t.Errorf("%s 之后的列表 = %v（共 %d），期望含 %s", step.name, claimIDs(page), page.Total, release.releaseID)
		}
	}

	// 提示用的是同一份集合。
	old := f.hiddenRelease("同目录的旧版本")
	f.exec(`UPDATE releases SET relative_directory='album' WHERE id=ANY($1::uuid[])`, []string{old.releaseID, target.releaseID})
	if hints, err := f.governance.LoadClaimHints(context.Background(), target.releaseID); err != nil || len(hints) != 0 {
		t.Fatalf("留下人工状态之前的提示 = %+v，错误 %v", hints, err)
	}
	f.claimMarker("release", old.releaseID, "genre", "值", f.operation(old.releaseID))
	if hints, err := f.governance.LoadClaimHints(context.Background(), target.releaseID); err != nil || len(hints) != 1 || hints[0].ID != old.releaseID {
		t.Errorf("留下人工状态之后的提示 = %+v，错误 %v", hints, err)
	}
	if _, err := f.governance.LoadClaimHints(context.Background(), uuid.New()); !errors.Is(err, catalog.ErrReleaseNotFound) {
		t.Errorf("不存在的发行得到 %v", err)
	}
}
