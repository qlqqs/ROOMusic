package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// tagCorrectionAlbum 给曲目写上专辑标签；同一上级目录里标签相同的专辑属于同一个修正范围。
func tagCorrectionAlbum(t *testing.T, app *integrationTestApplication, track, album string) {
	t.Helper()
	scan := uuid.New()
	mustExec(t, app, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, scan)
	mustExec(t, app, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value) VALUES($1,$2,'album','tag',false,$3)`, track, scan, album)
}

func correctionTitle(t *testing.T, app *integrationTestApplication, release string) string {
	t.Helper()
	return programString(t, app, `SELECT title FROM release_effective WHERE id=$1`, release)
}

func requireCorrectionTitle(t *testing.T, app *integrationTestApplication, release, want string) {
	t.Helper()
	if got := correctionTitle(t, app, release); got != want {
		t.Errorf("专辑名显示 %q，期望 %q", got, want)
	}
}

// answerCorrections 像调度器那样连续领取并作答，直到没有就绪的范围，返回问过的范围里的发行。
func answerCorrections(t *testing.T, f *curationFixture, answers func(curation.FillRelease) []curation.FillField) [][]string {
	t.Helper()
	batch := f.batch(t, "model")
	var asked [][]string
	for {
		claims, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
		requireCurationOK(t, err)
		if len(claims) == 0 {
			return asked
		}
		run := uuid.New()
		items, err := f.writer.ClaimCorrections(t.Context(), run, claims)
		requireCurationOK(t, err)
		for _, item := range items {
			var fields []curation.FillField
			var members []string
			for _, r := range item.Releases {
				members = append(members, r.ID)
				fields = append(fields, answers(r)...)
			}
			completeCorrection(t, f, run, batch, item, fields...)
			asked = append(asked, members)
		}
	}
}

func answerPathAlbum(r curation.FillRelease) []curation.FillField {
	return []curation.FillField{correctionPathAlbum(r)}
}

// 文字变化不改变范围欠不欠一次提问：做完的仍是做完，没做完的回到等待，请求时间照旧；待复核时不能领取。
func TestPostgreSQLCorrectionStateSurvivesTextChange(t *testing.T) {
	const stamp = "2026-01-02T03:04:05Z"
	const inFlight = `,run_id=gen_random_uuid(),claimed_at=now()`
	const manual = `,redo_requested_at='` + stamp + `'`
	const unanswered = `,operation_id=NULL,result='[]'`
	const shelved = `status='shelved',attempts=3,last_error='missing_row'`
	const retag, merge, addTrack = "原地改标签", "并入新范围", "原地加一首"
	// 所有情形共用一个应用，各用自己的上级目录，修正范围互不相连。
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	mustExec(t, app, `UPDATE tracks SET source_status='missing'`)
	for i, c := range []struct {
		change, name, set       string
		projected, verified     string
		requested, stillAsked   bool // 投影后、复核后是否仍带请求时间
		answered, ready, silent bool // 有旧答案；最后能否领取；投影后直接可领取，不经复核
	}{
		{change: retag, name: "完成", set: `status='done'`, projected: "done", verified: "done", answered: true},
		{change: retag, name: "全库重做还没问到", set: `status='done'` + manual, projected: "done", verified: "done", requested: true, stillAsked: true, answered: true, ready: true},
		{change: retag, name: "全库重做处理中", set: `status='done'` + inFlight + manual, projected: "done", verified: "done", requested: true, stillAsked: true, answered: true, ready: true},
		{change: retag, name: "等待", set: `status='waiting',attempts=2,last_error='missing_row'`, projected: "waiting", verified: "waiting", answered: true, ready: true},
		{change: retag, name: "单张手动重试", set: `status='waiting'` + manual, projected: "waiting", verified: "waiting", requested: true, stillAsked: true, answered: true, ready: true},
		{change: retag, name: "单张手动重试处理中", set: `status='in_progress'` + inFlight + manual, projected: "waiting", verified: "waiting", requested: true, stillAsked: true, answered: true, ready: true},
		{change: retag, name: "搁置", set: shelved, projected: "waiting", verified: "waiting", answered: true, ready: true},
		{change: retag, name: "没有答案的单张手动重试", set: `status='waiting'` + unanswered + manual, projected: "waiting", verified: "waiting", requested: true, stillAsked: true, ready: true, silent: true},
		{change: retag, name: "没有答案的全库重做", set: `status='done'` + unanswered + manual, projected: "waiting", verified: "waiting", ready: true, silent: true},
		{change: addTrack, name: "完成", set: `status='done'`, projected: "done", verified: "waiting", answered: true, ready: true},
		{change: addTrack, name: "全库重做还没问到", set: `status='done'` + manual, projected: "done", verified: "waiting", requested: true, answered: true, ready: true},
		{change: addTrack, name: "单张手动重试", set: `status='waiting'` + manual, projected: "waiting", verified: "waiting", requested: true, stillAsked: true, answered: true, ready: true},
		{change: merge, name: "全库重做还没问到", set: `status='done'` + manual, projected: "done", verified: "waiting", requested: true, answered: true, ready: true},
		{change: merge, name: "单张手动重试", set: `status='waiting'` + manual, projected: "waiting", verified: "waiting", requested: true, stillAsked: true, answered: true, ready: true},
		{change: merge, name: "搁置", set: shelved, projected: "waiting", verified: "waiting", answered: true, ready: true},
		{change: merge, name: "没有答案的单张手动重试", set: `status='waiting'` + unanswered + manual, projected: "waiting", verified: "waiting", requested: true, stillAsked: true, ready: true, silent: true},
		{change: merge, name: "没有答案的全库重做", set: `status='done'` + unanswered + manual, projected: "waiting", verified: "waiting", ready: true, silent: true},
	} {
		t.Run(c.change+"/"+c.name, func(t *testing.T) {
			parent := fmt.Sprintf("合成艺人%02d/", i)
			release, track := seedCorrectionRelease(t, app, f.rootID, parent+"合成专辑 甲", "扫描专辑")
			own := []string{release}
			tagCorrectionAlbum(t, app, track, "同名标签")
			refreshFixtureLayers(t, app, release)
			projectCorrections(t, app, release)
			answerCorrections(t, f, answerPathAlbum)
			mustExec(t, app, `UPDATE curation_correction_scopes SET `+c.set+` WHERE $1=ANY(release_ids)`, release)

			project := release
			switch c.change {
			case retag:
				mustExec(t, app, `UPDATE track_observations SET value='改过的标签' WHERE track_id=$1`, track)
			case addTrack:
				emptied, added := seedCorrectionRelease(t, app, f.rootID, parent+"合成专辑 甲", "新增曲目")
				own = append(own, emptied)
				mustExec(t, app, `UPDATE media SET release_id=$1,position=2 WHERE id=(SELECT medium_id FROM tracks WHERE id=$2)`, release, added)
			case merge:
				added, addedTrack := seedCorrectionRelease(t, app, f.rootID, parent+"合成专辑 乙", "扫描专辑")
				own = append(own, added)
				tagCorrectionAlbum(t, app, addedTrack, "同名标签")
				refreshFixtureLayers(t, app, added)
				project = added
			}
			projectCorrections(t, app, project)

			check := func(phase, status string, requested bool, version int) {
				t.Helper()
				if n := countRows(t, app, `SELECT count(*) FROM curation_correction_scopes WHERE $1=ANY(release_ids) AND status=$2 AND verify_version=$3
					AND run_id IS NULL AND last_error IS NULL AND (status='done' OR attempts=0)
					AND redo_requested_at IS NOT DISTINCT FROM CASE WHEN $4 THEN '`+stamp+`'::timestamptz END`, release, status, version, requested); n != 1 {
					t.Errorf("%s应为 %s、带请求=%t、复核版本 %d，实际 %s", phase, status, requested, version,
						programString(t, app, `SELECT json_agg(to_jsonb(s)-'result')::text FROM curation_correction_scopes s WHERE $1=ANY(release_ids)`, release))
				}
			}
			mine := func(members []string) bool {
				return slices.ContainsFunc(members, func(id string) bool { return slices.Contains(own, id) })
			}
			ready := func() int {
				t.Helper()
				claims, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
				requireCurationOK(t, err)
				return len(slices.DeleteFunc(claims, func(claim curation.CorrectionClaim) bool { return !mine(claim.Releases) }))
			}
			version := 0
			if c.silent {
				version = curation.FillVerifyVersion
			}
			check("投影后", c.projected, c.requested, version)
			if n := ready(); (n == 1) != c.silent {
				t.Errorf("投影后可领取 %d 个范围，期望可领取=%t", n, c.silent)
			}
			requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
			check("复核后", c.verified, c.stillAsked, curation.FillVerifyVersion)
			if c.answered {
				requireCorrectionTitle(t, app, release, "合成专辑 甲")
			}
			if n := ready(); (n == 1) != c.ready {
				t.Fatalf("复核后可领取 %d 个范围，期望可领取=%t", n, c.ready)
			}
			if c.ready {
				// 请求没有丢：模型真的再答一次，答完请求时间清掉。
				asked := slices.DeleteFunc(answerCorrections(t, f, answerPathAlbum), func(members []string) bool { return !mine(members) })
				if len(asked) != 1 {
					t.Errorf("应只再问一次，实际 %v", asked)
				}
				check("模型答完后", "done", false, curation.FillVerifyVersion)
				requireCorrectionTitle(t, app, release, "合成专辑 甲")
			}
		})
	}
}

// 新来的一张与旧专辑同名而并进它的范围，只投影新来的一张：旧值一直显示，再问时只有新来的格子没问过。
func TestPostgreSQLCorrectionScopeJoinedByNewAlbum(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	mustExec(t, app, `UPDATE tracks SET source_status='missing'`)
	old, oldTrack := seedCorrectionRelease(t, app, f.rootID, "合成艺人/合成专辑 甲", "扫描专辑")
	tagCorrectionAlbum(t, app, oldTrack, "同名标签")
	refreshFixtureLayers(t, app, old)
	projectCorrections(t, app, old)
	answerCorrections(t, f, answerPathAlbum)
	requireCorrectionTitle(t, app, old, "合成专辑 甲")
	oldKey := programString(t, app, `SELECT directory_key FROM curation_correction_scopes`)
	owner := programString(t, app, `SELECT operation_id FROM curation_correction_scopes`)

	added, addedTrack := seedCorrectionRelease(t, app, f.rootID, "合成艺人/合成专辑 乙", "扫描专辑")
	tagCorrectionAlbum(t, app, addedTrack, "同名标签")
	refreshFixtureLayers(t, app, added)
	projectCorrections(t, app, added)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes`)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key<>$1 AND release_ids @> ARRAY[$2,$3]::uuid[]`, oldKey, old, added)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_correction_values WHERE directory_key=$1`, oldKey)
	requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
	requireCorrectionTitle(t, app, old, "合成专辑 甲")
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND operation_id=$1
		AND result->0->'slot_fields' ? $2 AND NOT result->0->'slot_fields' ? $3`, owner, old, added)

	run, item := claimCorrection(t, f.writer)
	if got := item.Previous[curation.FillSlot{Target: old, Field: "album"}]; len(got) != 1 || got[0].Value != "合成专辑 甲" {
		t.Errorf("再问时应带上旧专辑已有的修正，实际 %+v", item.Previous)
	}
	requireCorrectionTitle(t, app, old, "合成专辑 甲")
	var fields []curation.FillField
	for _, r := range item.Releases {
		fields = append(fields, correctionPathAlbum(r))
	}
	completeCorrection(t, f, run, f.batch(t, "model"), item, fields...)
	requireCorrectionTitle(t, app, old, "合成专辑 甲")
	requireCorrectionTitle(t, app, added, "合成专辑 乙")
}

// 「艺人／专辑」目录里没有艺人标签的专辑，由模型从上级目录补出专辑艺人。补完后它不会与同艺人的其他专辑连成新范围而反复重问。
func TestPostgreSQLCorrectionAddedArtistKeepsScope(t *testing.T) {
	const artist = "合成艺人"
	folderArtist := func(r curation.FillRelease) []curation.FillField {
		if r.Scan["album_artist"] == artist {
			return nil
		}
		segment := 0
		return []curation.FillField{{Target: r.ID, Field: "album_artist", Value: artist,
			Source: curation.FillCitation{File: r.Files[0].ID, Segment: &segment, Quote: artist}}}
	}
	for _, bothUntagged := range []bool{false, true} {
		name := "另一张标签齐全"
		if bothUntagged {
			name = "两张都没有艺人标签"
		}
		t.Run(name, func(t *testing.T) {
			f := newProgramFixture(t)
			f.enable(t)
			app := f.application
			seed := func(title string, untagged bool) string {
				release, _ := seedCorrectionRelease(t, app, f.rootID, artist+"/"+title, "曲目")
				if untagged {
					mustExec(t, app, `UPDATE releases SET artist='未知艺术家',album_artist=NULL WHERE id=$1`, release)
					mustExec(t, app, `UPDATE tracks SET artist='未知艺术家' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release)
				}
				refreshFixtureLayers(t, app, release)
				return release
			}
			target, other := seed("专辑二", true), seed("专辑一", bothUntagged)
			f.run(t)
			asked := answerCorrections(t, f.curationFixture, folderArtist)
			for _, release := range []string{target, other} {
				if n := len(slices.DeleteFunc(slices.Clone(asked), func(ids []string) bool { return !slices.Contains(ids, release) })); n != 1 {
					t.Fatalf("发行 %s 应被问过一次，实际 %d 次", release, n)
				}
			}
			for minute := range 6 {
				if got := programString(t, app, `SELECT coalesce(album_artist,'') FROM release_effective WHERE id=$1`, target); got != artist {
					t.Fatalf("第 %d 分钟专辑艺人 %q，期望 %q", minute, got, artist)
				}
				if again := answerCorrections(t, f.curationFixture, folderArtist); len(again) != 0 {
					t.Fatalf("第 %d 分钟文件没有变化，却又问了 %v", minute, again)
				}
				f.clock.advance(t, time.Minute)
			}
		})
	}
}

// 同艺人目录的成员变化后，其余专辑已完成的修正不变，也不重问。
func TestPostgreSQLCorrectionArtistFolderChangeKeepsOthers(t *testing.T) {
	for _, change := range []string{"新增一张", "人工改另一张的专辑艺人", "移走另一张"} {
		t.Run(change, func(t *testing.T) {
			f := newProgramFixture(t)
			f.enable(t)
			app := f.application
			one, _ := seedCorrectionRelease(t, app, f.rootID, "合成艺人/专辑一", "扫描专辑")
			two, _ := seedCorrectionRelease(t, app, f.rootID, "合成艺人/专辑二", "扫描专辑")
			refreshFixtureLayers(t, app, one, two)
			f.run(t)
			answerCorrections(t, f.curationFixture, answerPathAlbum)
			f.clock.advance(t, time.Minute)
			requireCorrectionTitle(t, app, one, "专辑一")
			snapshot := func() string {
				return programString(t, app, `SELECT jsonb_build_array((SELECT to_jsonb(s) FROM curation_correction_scopes s WHERE $1=ANY(release_ids)),
					(SELECT jsonb_agg(to_jsonb(v) ORDER BY id) FROM curation_correction_values v WHERE release_id=$1))::text`, one)
			}
			before := snapshot()

			var fresh []string
			switch change {
			case "新增一张":
				three, _ := seedCorrectionRelease(t, app, f.rootID, "合成艺人/专辑三", "扫描专辑")
				refreshFixtureLayers(t, app, three)
				fresh = append(fresh, three)
			case "人工改另一张的专辑艺人":
				f.correct(t, two, countRows(t, app, `SELECT edit_revision FROM releases WHERE id=$1`, two), map[string]any{"album_artist": setChange("人工艺人")})
			case "移走另一张":
				mustExec(t, app, `UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, two)
			}
			f.clock.advance(t, 6*time.Hour)
			requireCorrectionTitle(t, app, one, "专辑一")
			if after := snapshot(); after != before {
				t.Errorf("其余专辑的范围或修正变了\n之前 %s\n之后 %s", before, after)
			}
			if asked := slices.Concat(answerCorrections(t, f.curationFixture, answerPathAlbum)...); !slices.Equal(asked, fresh) {
				t.Errorf("应只问新增的 %v，实际问了 %v", fresh, asked)
			}
		})
	}
}

// 升级前同一位艺人的专辑合在一个范围里，一次修正写了其中每一张。升级后的第一轮整理把它拆成单张：
// 做完的不重问，修正值、“已核实”和操作记录照旧，识别不重新排队，撤销原操作仍能撤下它写过的每一张。
func TestPostgreSQLCorrectionArtistScopesSplitOnUpgrade(t *testing.T) {
	const perArtist = 3
	type oldState struct {
		name, set  string
		corrected  bool
		wantStatus string
		// 原样带走的次数与错误照抄；重新等待的从零计次。
		wantAttempts int
		wantError    string
	}
	const unanswered = `,operation_id=NULL,result='[]',finished_at=NULL,model=NULL`
	states := []oldState{
		{name: "有修正", set: `status='done'`, corrected: true, wantStatus: "done", wantAttempts: 1},
		{name: "没有需要修正的", set: `status='done'`, wantStatus: "done", wantAttempts: 1},
		{name: "等待中", set: `status='waiting',attempts=1,last_error='missing_row'` + unanswered, wantStatus: "waiting", wantAttempts: 1, wantError: "missing_row"},
		{name: "处理中", set: `status='in_progress',attempts=1,run_id=gen_random_uuid(),claimed_at=now()` + unanswered, wantStatus: "waiting"},
		{name: "搁置", set: `status='shelved',attempts=1,last_error='output_limit'` + unanswered, wantStatus: "waiting"},
		{name: "三次失败", set: `status='shelved',attempts=3,last_error='missing_row'` + unanswered, wantStatus: "waiting"},
		{name: "有修正后重试三次失败", set: `status='shelved',attempts=3,last_error='missing_row'`, corrected: true, wantStatus: "waiting"},
	}
	artists := len(states)
	f := newProgramFixture(t)
	f.enable(t)
	app := f.application
	// 待处理项按数据库时间排队，程序时钟不能落后于它。
	f.clock.now.Store(time.Now().UnixNano())
	for _, source := range []string{"lrclib", "coverartarchive"} {
		f.sourceEnabled(t, source, false)
	}
	mustExec(t, app, `UPDATE tracks SET source_status='missing'`)
	var all []string
	groups := make([][]string, artists)
	stateOf := map[string]oldState{}
	for i := range artists {
		for j := range perArtist {
			release, _ := seedCorrectionRelease(t, app, f.rootID, fmt.Sprintf("合成艺人%d/专辑%d", i, j), "扫描专辑")
			groups[i] = append(groups[i], release)
			stateOf[release] = states[i]
		}
		slices.Sort(groups[i])
		all = append(all, groups[i]...)
	}
	refreshFixtureLayers(t, app, all...)
	projectCorrections(t, app, all...)
	b3RequireCount(t, app, len(all), `SELECT count(*) FROM curation_correction_scopes`)

	// 先按单张做完，再把每位艺人的三张改写成旧版的样子：一个范围、一次操作。
	files := map[string][]string{}
	fileSource := func(file curation.FillFile) string {
		return operations.Fingerprint([]any{file.ID, file.Path, file.Cue, file.Tags, file.CueTags})
	}
	answerCorrections(t, f.curationFixture, func(r curation.FillRelease) []curation.FillField {
		for _, file := range r.Files {
			files[r.ID] = append(files[r.ID], fileSource(file))
		}
		if !stateOf[r.ID].corrected {
			return nil
		}
		return answerPathAlbum(r)
	})
	digest := func(ids ...string) string {
		var sources []string
		for _, id := range ids {
			sources = append(sources, files[id]...)
		}
		slices.Sort(sources)
		return operations.Fingerprint(sources)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids=ARRAY[$1::uuid] AND source_digest=$2`, all[0], digest(all[0]))
	// 先让识别按修正后的资料做完，之后工作状态若有变化，就只来自拆分。
	f.run(t)
	f.clock.advance(t, 6*time.Hour)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=ANY($1::uuid[]) AND needs_work`, all)
	owners := map[string]string{}
	for i, ids := range groups {
		state := states[i]
		var directories []string
		for j := range perArtist {
			directories = append(directories, fmt.Sprintf("合成艺人%d/专辑%d", i, j))
		}
		key := operations.Fingerprint([]any{[]string{f.rootID}, directories})
		owner := programString(t, app, `SELECT coalesce(min(operation_id::text),'') FROM curation_correction_scopes WHERE release_ids<@$1::uuid[]`, ids)
		if (owner != "") != state.corrected {
			t.Fatalf("%s 的旧操作 %q", state.name, owner)
		}
		mustExec(t, app, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,attempts,model,operation_id,finished_at,verify_version,result)
			SELECT $1,$2,$3,'done',1,min(s.model),nullif($4,'')::uuid,min(s.finished_at),min(s.verify_version),
			coalesce((SELECT jsonb_agg(CASE WHEN n=1 THEN e||jsonb_build_object('slot_fields',(SELECT jsonb_object_agg(k.key,k.value) FROM curation_correction_scopes o, jsonb_each(o.result->0->'slot_fields') k WHERE o.release_ids<@$2::uuid[])) ELSE e-'slot_fields' END ORDER BY n)
				FROM (SELECT e,row_number() OVER (ORDER BY o.directory_key,i) n FROM curation_correction_scopes o, jsonb_array_elements(o.result) WITH ORDINALITY x(e,i) WHERE o.release_ids<@$2::uuid[]) entries),'[]')
			FROM curation_correction_scopes s WHERE s.release_ids<@$2::uuid[]`, key, ids, digest(ids...), owner)
		mustExec(t, app, `UPDATE curation_correction_values SET directory_key=$1,source_digest=$2,operation_id=nullif($3,'')::uuid WHERE release_id=ANY($4::uuid[])`, key, digest(ids...), owner, ids)
		mustExec(t, app, `DELETE FROM curation_correction_scopes WHERE release_ids<@$1::uuid[] AND directory_key<>$2`, ids, key)
		mustExec(t, app, `UPDATE curation_correction_scopes SET `+state.set+` WHERE directory_key=$1`, key)
		if state.name == "有修正" {
			// 人工核实过的模型值：依据还在，不再待核实。
			mustExec(t, app, `UPDATE curation_correction_values SET unverified=false,
				review_basis='[{"field":"album","reason":"quote_not_found"}]' WHERE release_id=$1`, ids[0])
		}
		for _, id := range ids {
			owners[id] = owner
		}
	}
	refreshFixtureLayers(t, app, all...)
	queries := func() string {
		f.source.callsMu.Lock()
		defer f.source.callsMu.Unlock()
		return fmt.Sprint(f.source.calls)
	}
	b3RequireCount(t, app, artists, `SELECT count(*) FROM curation_correction_scopes`)
	titles := func() string {
		return programString(t, app, `SELECT jsonb_object_agg(id,title)::text FROM release_effective WHERE id=ANY($1::uuid[])`, all)
	}
	values := func() string {
		return programString(t, app, `SELECT jsonb_agg(to_jsonb(v)-'directory_key'-'source_digest' ORDER BY id)::text FROM curation_correction_values v`)
	}
	queue := func() string {
		return programString(t, app, `SELECT jsonb_object_agg(target_id,jsonb_build_array(status,needs_work,manual_requested_at,redo_requested_at,patrol_revision,identity_digest))::text
			FROM curation_work_states WHERE subject='release' AND target_id=ANY($1::uuid[])`, all)
	}
	records := func() string {
		return programString(t, app, `SELECT jsonb_agg(to_jsonb(o) ORDER BY id)::text FROM operations o`)
	}
	before := map[string]string{"显示的专辑名": titles(), "修正值与核实状态": values(), "识别的工作状态": queue(), "操作记录": records(), "外部查询次数": queries()}
	corrected := all[slices.IndexFunc(all, func(id string) bool { return stateOf[id].name == "有修正" })]
	if title := correctionTitle(t, app, corrected); !strings.HasPrefix(title, "专辑") {
		t.Fatalf("改写成旧版后修正应仍显示，实际 %q", title)
	}

	// 第一轮拆分，第二轮确认之后不再变化。
	f.clock.advance(t, 6*time.Hour)
	f.clock.advance(t, 6*time.Hour)

	for name, after := range map[string]string{"显示的专辑名": titles(), "修正值与核实状态": values(), "识别的工作状态": queue(), "操作记录": records(), "外部查询次数": queries()} {
		if after != before[name] {
			t.Errorf("拆分后%s变了\n之前 %.600s\n之后 %.600s", name, before[name], after)
		}
	}
	b3RequireCount(t, app, len(all), `SELECT count(*) FROM curation_correction_scopes WHERE cardinality(release_ids)=1`)
	b3RequireCount(t, app, len(all), `SELECT count(*) FROM curation_correction_scopes`)
	for _, id := range all {
		state := stateOf[id]
		if n := countRows(t, app, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids=ARRAY[$1::uuid] AND source_digest=$2 AND status=$3 AND attempts=$4
			AND coalesce(last_error,'')=$5 AND coalesce(operation_id::text,'')=$6 AND run_id IS NULL AND verify_version=$7 AND redo_requested_at IS NULL`,
			id, digest(id), state.wantStatus, state.wantAttempts, state.wantError, owners[id], curation.FillVerifyVersion); n != 1 {
			t.Fatalf("%s 拆开后的范围 %s", state.name, programString(t, app, `SELECT to_jsonb(s)::text FROM curation_correction_scopes s WHERE $1=ANY(release_ids)`, id))
		}
	}
	// 做完的一张也不再问，只有原来就没做完的还会问。
	for _, ids := range answerCorrections(t, f.curationFixture, func(curation.FillRelease) []curation.FillField { return nil }) {
		if state := stateOf[ids[0]]; state.wantStatus == "done" {
			t.Errorf("%s 的专辑又被问了一次", state.name)
		}
	}
	f.undo(t, owners[corrected])
	for _, ids := range groups {
		if slices.Contains(ids, corrected) {
			for _, id := range ids {
				requireCorrectionTitle(t, app, id, "扫描专辑")
			}
		}
	}
}

// 批量改标签后许多范围同时等复核，一轮内全部完成，不分批等下一轮；有一个正被别的事务占着、有一个又变了，都不妨碍其余的。
func TestPostgreSQLCorrectionReverifiesAllScopesInOneRound(t *testing.T) {
	const albums = 30
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	mustExec(t, app, `UPDATE tracks SET source_status='missing'`)
	var releases, tracks []string
	for i := range albums {
		release, track := seedCorrectionRelease(t, app, f.rootID, fmt.Sprintf("合成目录%02d", i), "扫描专辑")
		releases, tracks = append(releases, release), append(tracks, track)
	}
	refreshFixtureLayers(t, app, releases...)
	projectCorrections(t, app, releases...)
	answerCorrections(t, f, answerPathAlbum)
	corrected := `SELECT count(*) FROM release_effective WHERE id=ANY($1::uuid[]) AND title LIKE '合成目录%'`
	b3RequireCount(t, app, albums, corrected, releases)

	const comment = `UPDATE tracks SET scan_tags=jsonb_build_object('comments',jsonb_build_array(jsonb_build_object('key','COMMENT','value',$2::text))) WHERE id=ANY($1::uuid[])`
	mustExec(t, app, comment, tracks, "改过的备注")
	projectCorrections(t, app, releases...)
	b3RequireCount(t, app, albums, `SELECT count(*) FROM curation_correction_scopes WHERE verify_version=0`)
	held, changed := releases[albums/2], tracks[albums/3]
	mustExec(t, app, comment, []string{changed}, "又改过的备注")
	tx, err := app.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	var key string
	requireCurationOK(t, tx.QueryRowContext(t.Context(), `SELECT directory_key FROM curation_correction_scopes WHERE $1=ANY(release_ids) FOR UPDATE`, held).Scan(&key))

	requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
	b3RequireCount(t, app, albums-1, `SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND verify_version=$1 AND directory_key<>$2`, curation.FillVerifyVersion, key)
	b3RequireCount(t, app, albums-1, corrected, releases)
	requireCurationOK(t, tx.Rollback())
	requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
	b3RequireCount(t, app, albums, corrected, releases)
	b3RequireCount(t, app, albums, `SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND verify_version=$1`, curation.FillVerifyVersion)
}
