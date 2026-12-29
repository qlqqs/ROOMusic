package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
	"github.com/qlqq/roomusic/backend/internal/recommend"
	"github.com/qlqq/roomusic/backend/internal/similar"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type playlistTestDecoders struct{}

func (playlistTestDecoders) HasDecoder(name string) bool { return name == "flac" }

type playlistToolInput = map[string]any

func playlistTestSimilarity(t *testing.T, f *subsonicBrowseFixture) *similar.Service {
	return similar.New(catalog.NewStore(f.app.database), func() bool { return true },
		func(...string) { t.Error("查询种子不应触发后台分析") }, func() float64 { return 0 })
}

func playlistTestRegistry(t *testing.T, f *subsonicBrowseFixture, clock recommend.Clock, sound *similar.Service) *tool.Registry {
	t.Helper()
	db := f.app.database
	store := catalog.NewStore(db)
	conf := stewardConfig{
		audio:           playback.NewService(db, nil, playback.WithRenderDecoders(playlistTestDecoders{})),
		recommendations: recommend.New(db, sound, time.UTC, clock),
	}
	reads := governance.NewStore(db)
	defs := catalogtools.StewardTools(store, reads)
	defs = append(defs, (stewardToolServices{database: db}).configuredTools(&conf)...)
	return registerStewardTools(defs, reads, identity.NewGuardWithSameHost(db), runtime.NewStore(db), conf).chat
}

type playlistToolClient struct {
	reg    *tool.Registry
	caller tool.Caller
}

func (c playlistToolClient) invoke(t *testing.T, name string, input playlistToolInput) (tool.Result, error) {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return c.reg.Invoke(t.Context(), c.caller, name, raw)
}

func (c playlistToolClient) read(t *testing.T, name string, input playlistToolInput, out any) {
	t.Helper()
	res, err := c.invoke(t, name, input)
	if err != nil || res.Truncated {
		t.Fatalf("%s 调用失败：%v，截断 %t", name, err, res.Truncated)
	}
	if err = json.Unmarshal(res.Output, out); err != nil {
		t.Fatalf("%s 输出：%v，%s", name, err, res.Output)
	}
}
func (c playlistToolClient) failure(t *testing.T, name string, input playlistToolInput, code tool.ErrorCode) string {
	t.Helper()
	res, err := c.invoke(t, name, input)
	var failure *tool.Error
	if !errors.As(err, &failure) || failure.Code != code || len(res.Output) != 0 {
		t.Fatalf("%s 应返回 %s，实际 %v，输出 %s", name, code, err, res.Output)
	}
	return failure.Message
}
func (c playlistToolClient) page(t *testing.T, name string, input playlistToolInput) recommend.TrackPage {
	t.Helper()
	var page recommend.TrackPage
	c.read(t, name, input, &page)
	if page.Tracks == nil {
		t.Fatal("缺少 tracks 数组")
	}
	return page
}
func playlistPageIDs(page recommend.TrackPage) []string {
	ids := make([]string, len(page.Tracks))
	for i, track := range page.Tracks {
		ids[i] = track.ID
	}
	return ids
}
func checkPlaylistPage(t *testing.T, page recommend.TrackPage, matched int, want ...string) {
	t.Helper()
	if ids := playlistPageIDs(page); page.Matched != matched || !slices.Equal(ids, want) {
		t.Fatalf("matched_count=%d，曲序 %v，期望 %d、%v", page.Matched, ids, matched, want)
	}
}
func playlistWhere(field, op string, value any) playlistToolInput {
	return playlistToolInput{"all": []playlistToolInput{{"field": field, "op": op, "value": value}}}
}

func TestPostgreSQLStewardPlaylistTools(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	clock := &recommendationTestClock{scheduledScanTestClock{now: now}}
	sound := playlistTestSimilarity(t, f)
	reg := playlistTestRegistry(t, f, clock, sound)
	member := playlistToolClient{reg, tool.Caller{User: identity.User{ID: f.app.createUser(t, "user").id, Role: "user"}, Source: tool.SourceChat}}
	admin := playlistToolClient{reg, tool.Caller{User: identity.User{ID: f.admin.id, Role: "admin"}, Source: tool.SourceChat}}
	before := countRows(t, f.app, "SELECT count(*) FROM personal_playlists")
	t.Run("empty_sound_tags", func(t *testing.T) {
		var groups map[string][]recommend.TagCount
		member.read(t, "list_sound_tags", playlistToolInput{}, &groups)
		want := map[string][]recommend.TagCount{"genre": {}, "mood": {}, "theme": {}, "instrument": {}}
		if !reflect.DeepEqual(groups, want) {
			t.Fatalf("空词表为 %+v", groups)
		}
	})
	writePlaylistAnalysis(t, f)
	// 空词表已装入空索引，刷新后才能查到新写入的分析结果。
	if err := sound.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Run("availability_and_roles", func(t *testing.T) {
		off := playlistTestRegistry(t, f, clock, similar.New(catalog.NewStore(f.app.database), func() bool { return false }, nil, nil))
		for _, c := range []playlistToolClient{member, admin} {
			for _, on := range []bool{true, false} {
				client := c
				if !on {
					client.reg = off
				}
				list := client.reg.ListContext(t.Context(), client.caller)
				for _, name := range []string{"list_sound_tags", "find_tracks", "similar_tracks", "draft_playlist"} {
					i := slices.IndexFunc(list, func(d tool.Definition) bool { return d.Name == name })
					want := on || name == "find_tracks" || name == "draft_playlist"
					if (i >= 0) != want {
						t.Fatalf("声音可用 %t，%s 的 %s 可见性错误", on, c.caller.User.Role, name)
					}
					if want && (list[i].Scope != tool.ScopeRead || list[i].MinRole != tool.RoleMember) {
						t.Fatal(name, list[i].Scope, list[i].MinRole)
					}
				}
				id := f.tracks["Maple Song"]
				draft := recommend.PlaylistDraft{}
				client.read(t, "draft_playlist", playlistToolInput{"title": "试听", "track_ids": []string{id}}, &draft)
				if !slices.Equal(draft.IDs, []string{id}) {
					t.Fatal(draft)
				}
				page := client.page(t, "find_tracks", playlistToolInput{"where": playlistWhere("track.title", "eq", "Maple Song")})
				checkPlaylistPage(t, page, 1, id)
				if page.Tracks[0].Title != "Maple Song" || page.Tracks[0].Artist != "Zenith Group" || page.Tracks[0].Album != subsonicMaple || page.Tracks[0].Year == nil || *page.Tracks[0].Year != 2010 || page.Tracks[0].Scores != nil {
					t.Fatal(page)
				}
				if on {
					var groups map[string][]recommend.TagCount
					client.read(t, "list_sound_tags", playlistToolInput{}, &groups)
					near := client.page(t, "similar_tracks", playlistToolInput{"seeds": []playlistToolInput{{"type": "track", "id": id}}, "count": 1})
					if near.Matched != 5 || len(near.Tracks) != 1 || near.Tracks[0].ID == id {
						t.Fatal(near)
					}
				} else {
					client.failure(t, "find_tracks", playlistToolInput{"tags": []playlistToolInput{{"key": "instrumental", "min": 0}}}, "sonic_unavailable")
				}
			}
		}
	})
	t.Run("sound_tags_and_scores", func(t *testing.T) { checkPlaylistTags(t, member, f) })
	t.Run("genre_and_artist", func(t *testing.T) { checkPlaylistMetadata(t, member, admin, f) })
	t.Run("listening", func(t *testing.T) { checkPlaylistListening(t, member, admin, f, now) })
	t.Run("seeds", func(t *testing.T) { checkPlaylistSeeds(t, member, f) })
	t.Run("draft_and_unavailable_sources", func(t *testing.T) { checkPlaylistDraft(t, member, f) })
	if after := countRows(t, f.app, "SELECT count(*) FROM personal_playlists"); before != after {
		t.Fatalf("调用前后歌单数由 %d 变为 %d", before, after)
	}
}

var playlistScoreKeys = []string{"instrumental", "theme:calm", "mood:sad", "danceability", "instrument:piano", "mood:relaxed"}

func writePlaylistAnalysis(t *testing.T, f *subsonicBrowseFixture) {
	t.Helper()
	keys := sonic.TagKeys()
	for i, row := range []struct {
		title  string
		vector [3]float32
	}{
		{"Maple Song", [3]float32{1, 0, 0}}, {"Blue Song", [3]float32{1, 0, 0}},
		{"Overture", [3]float32{0, 1, 0}}, {"Duet & Guests", [3]float32{0, 1, 0}},
		{"Cue One", [3]float32{0, 1, 0}}, {"Cue Two", [3]float32{0, 0, 1}},
	} {
		var v sonic.Embedding
		copy(v[:], row.vector[:])
		vector, err := sonic.EncodeEmbedding(v)
		if err != nil {
			t.Fatal(err)
		}
		var scores sonic.Tags
		for j, key := range playlistScoreKeys {
			score := float32(j+1) / 10
			if j == 0 && i < 2 {
				score = 1
			}
			scores[slices.Index(keys[:], key)] = score
		}
		tags, err := sonic.EncodeTags(scores)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, f.app, `INSERT INTO track_embeddings(track_id,model,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,embedding,tags,tags_version)
 SELECT id,$2,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,'done',$3,$4,$5 FROM tracks WHERE id=$1`, f.tracks[row.title], sonic.Model, vector, tags, sonic.TagsVersion)
	}
}

func checkPlaylistTags(t *testing.T, c playlistToolClient, f *subsonicBrowseFixture) {
	t.Helper()
	var atZero, atOne, defaults map[string][]recommend.TagCount
	c.read(t, "list_sound_tags", playlistToolInput{"threshold": 0}, &atZero)
	c.read(t, "list_sound_tags", playlistToolInput{"threshold": 1}, &atOne)
	c.read(t, "list_sound_tags", playlistToolInput{}, &defaults)
	keys := sonic.TagKeys()
	want := map[string][]recommend.TagCount{}
	for _, key := range keys {
		group, _, ok := strings.Cut(key, ":")
		if !ok {
			group = "mood"
		}
		want[group] = append(want[group], recommend.TagCount{Key: key, Count: 6})
	}
	for group, items := range want {
		slices.SortFunc(items, func(a, b recommend.TagCount) int { return strings.Compare(a.Key, b.Key) })
		if group == "genre" {
			want[group] = items[:80]
		}
	}
	if len(atZero["mood"]) != 9 || !reflect.DeepEqual(atZero, want) {
		t.Fatalf("阈值 0 词表不符，mood=%v，genre=%v", atZero["mood"], atZero["genre"])
	}
	want = map[string][]recommend.TagCount{"genre": {}, "mood": {{Key: "instrumental", Count: 2}}, "theme": {}, "instrument": {}}
	if !reflect.DeepEqual(atOne, want) {
		t.Fatal(atOne)
	}
	want["mood"] = []recommend.TagCount{{Key: "mood:relaxed", Count: 6}, {Key: "instrumental", Count: 2}}
	want["instrument"] = []recommend.TagCount{{Key: "instrument:piano", Count: 6}}
	if !reflect.DeepEqual(defaults, want) {
		t.Fatal(defaults)
	}
	tags := make([]playlistToolInput, len(playlistScoreKeys))
	for i, key := range playlistScoreKeys {
		tags[i] = playlistToolInput{"key": key, "min": 0}
	}
	page := c.page(t, "find_tracks", playlistToolInput{"tags": tags, "limit": 2})
	first := []string{f.tracks["Maple Song"], f.tracks["Blue Song"]}
	slices.Sort(first)
	checkPlaylistPage(t, page, 6, first...)
	for _, track := range page.Tracks {
		if !slices.Equal(track.Scores, []float64{1, 51.0 / 255, 77.0 / 255, 102.0 / 255, 128.0 / 255, 153.0 / 255}) {
			t.Fatal(track)
		}
	}
	c.failure(t, "find_tracks", playlistToolInput{"tags": append(tags, tags[0])}, tool.CodeInvalidInput)
	c.failure(t, "find_tracks", playlistToolInput{"sort": "tag_score"}, tool.CodeInvalidInput)
}

func checkPlaylistMetadata(t *testing.T, c, admin playlistToolClient, f *subsonicBrowseFixture) {
	t.Helper()
	maple, blue := f.albums[subsonicMaple].release, f.albums[subsonicBlue].release
	mustExec(t, f.app, `UPDATE releases SET genres=ARRAY['Rock','Ambient%_~Wave'] WHERE id=$1`, maple)
	mustExec(t, f.app, `UPDATE releases SET genres=ARRAY['AmbientXYZWave'] WHERE id=$1`, blue)
	refreshFixtureLayers(t, f.app, maple, blue)
	for _, condition := range []playlistToolInput{playlistWhere("album.genre", "eq", "ambient%_~wave"), playlistWhere("album.genre", "contains", "%_~w")} {
		var search struct {
			Items []struct {
				ID string `json:"track_id"`
			} `json:"items"`
		}
		c.read(t, "search_library", playlistToolInput{"type": "tracks", "where": condition}, &search)
		if len(search.Items) != 1 || search.Items[0].ID != f.tracks["Maple Song"] {
			t.Fatal(search)
		}
		checkPlaylistPage(t, c.page(t, "find_tracks", playlistToolInput{"where": condition}), 1, search.Items[0].ID)
	}
	duet := playlistWhere("track.title", "eq", "Duet & Guests")
	checkPlaylistPage(t, c.page(t, "find_tracks", playlistToolInput{"where": duet}), 1, f.tracks["Duet & Guests"])
	for _, name := range []string{"Alice Guest", "Beacon Soloist"} {
		page := c.page(t, "find_tracks", playlistToolInput{"where": duet, "exclude_artist_ids": []string{f.artists[name]}})
		checkPlaylistPage(t, page, 0)
	}
	input := playlistToolInput{"where": playlistWhere("album.source.genre", "eq", "scan")}
	msg := c.failure(t, "find_tracks", input, tool.CodeInvalidInput)
	if !strings.Contains(msg, "仅管理员") {
		t.Fatal(msg)
	}
	if page := admin.page(t, "find_tracks", input); page.Matched == 0 {
		t.Fatal(page)
	}
}

func checkPlaylistListening(t *testing.T, member, admin playlistToolClient, f *subsonicBrowseFixture, now time.Time) {
	t.Helper()
	a, b, never := f.tracks["Maple Song"], f.tracks["Blue Song"], f.tracks["Overture"]
	boundary := now.Add(-30 * 24 * time.Hour)
	where := playlistToolInput{"any": []playlistToolInput{{"field": "track.title", "op": "eq", "value": "Maple Song"}, {"field": "track.title", "op": "eq", "value": "Blue Song"}, {"field": "track.title", "op": "eq", "value": "Overture"}}}
	for i, c := range []playlistToolClient{member, admin} {
		fav, other := a, b
		if i == 1 {
			fav, other = b, a
		}
		mustExec(t, f.app, `INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)`, c.caller.User.ID, fav)
		mustExec(t, f.app, `INSERT INTO rating_tracks(user_id,track_id,rating) VALUES($1,$2,5),($1,$3,1)`, c.caller.User.ID, fav, other)
		for _, row := range []struct {
			id string
			at time.Time
		}{{fav, boundary}, {fav, boundary.Add(-time.Hour)}, {other, boundary.Add(-time.Microsecond)}} {
			mustExec(t, f.app, `INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,played_at,started_at)
 VALUES($1,$2,gen_random_uuid(),60,$3,$3)`, c.caller.User.ID, row.id, row.at)
		}
	}
	for i, c := range []playlistToolClient{member, admin} {
		fav, other := a, b
		if i == 1 {
			fav, other = b, a
		}
		tied := []string{never, f.tracks["Duet & Guests"]}
		slices.Sort(tied)
		for _, order := range []string{"most_played", "least_recently_played"} {
			page := c.page(t, "find_tracks", playlistToolInput{"where": playlistToolInput{"any": []playlistToolInput{
				{"field": "track.title", "op": "eq", "value": "Overture"}, {"field": "track.title", "op": "eq", "value": "Duet & Guests"},
			}}, "sort": order})
			checkPlaylistPage(t, page, 2, tied...)
		}
		for _, tc := range []struct {
			filter playlistToolInput
			order  string
			want   []string
		}{
			{playlistToolInput{"favorite": true}, "most_played", []string{fav}},
			{playlistToolInput{"favorite": false}, "least_recently_played", []string{never, other}},
			{playlistToolInput{"rating_min": 5}, "most_played", []string{fav}},
			{playlistToolInput{"rating_max": 1}, "most_played", []string{other}},
			{playlistToolInput{"play_count_min": 2, "play_count_max": 2}, "most_played", []string{fav}},
			{playlistToolInput{"played_within_days": 30}, "most_played", []string{fav}},
			{playlistToolInput{"not_played_within_days": 30}, "least_recently_played", []string{never, other}},
			{playlistToolInput{}, "most_played", []string{fav, other, never}},
			{playlistToolInput{}, "least_recently_played", []string{never, other, fav}},
		} {
			page := c.page(t, "find_tracks", playlistToolInput{"where": where, "listening": tc.filter, "sort": tc.order})
			checkPlaylistPage(t, page, len(tc.want), tc.want...)
		}
	}
}

func checkPlaylistSeeds(t *testing.T, c playlistToolClient, f *subsonicBrowseFixture) {
	t.Helper()
	track := f.tracks["Maple Song"]
	blue, y, z := f.tracks["Blue Song"], f.tracks["Cue One"], f.tracks["Cue Two"]
	album := f.albums[subsonicZebra].group
	artist := f.artists["Echo Ensemble"]
	for _, tc := range []struct {
		track, album, artist float64
		want                 []string
	}{
		{10, 1, 1, []string{blue, y, z}}, {1, 10, 1, []string{y, blue, z}}, {1, 1, 10, []string{y, z, blue}},
	} {
		seeds := []playlistToolInput{{"type": "track", "id": track, "weight": tc.track}, {"type": "album", "id": album, "weight": tc.album}, {"type": "artist", "id": artist, "weight": tc.artist}}
		page := c.page(t, "similar_tracks", playlistToolInput{"seeds": seeds})
		checkPlaylistPage(t, page, 3, tc.want...)
	}
	seeds := []playlistToolInput{{"type": "track", "id": track}, {"type": "album", "id": album}, {"type": "artist", "id": artist}}
	page := c.page(t, "similar_tracks", playlistToolInput{"seeds": seeds, "exclude_track_ids": []string{y}, "count": 1})
	checkPlaylistPage(t, page, 2, blue)
	checkPlaylistPage(t, c.page(t, "similar_tracks", playlistToolInput{"seeds": seeds, "where": playlistWhere("album.year", "eq", 1)}), 0)
	mustExec(t, f.app, `INSERT INTO favorite_tracks(user_id,track_id) VALUES ($1,$2)`, c.caller.User.ID, blue)
	checkPlaylistPage(t, c.page(t, "similar_tracks", playlistToolInput{"seeds": seeds, "listening": playlistToolInput{"favorite": true}}), 1, blue)
	page = c.page(t, "similar_tracks", playlistToolInput{"seeds": seeds, "tags": []playlistToolInput{{"key": "instrumental", "min": 1}}})
	checkPlaylistPage(t, page, 1, blue)
	if !slices.Equal(page.Tracks[0].Scores, []float64{1}) {
		t.Fatal(page)
	}
	for _, tc := range []struct {
		seed playlistToolInput
		code tool.ErrorCode
	}{
		{playlistToolInput{"id": strings.Repeat("g", 36), "type": "track"}, tool.CodeInvalidInput},
		{playlistToolInput{"id": track, "type": "playlist"}, tool.CodeInvalidInput},
		{playlistToolInput{"id": track, "type": "album"}, tool.CodeTargetNotFound},
		{playlistToolInput{"id": uuid.New(), "type": "track"}, tool.CodeTargetNotFound},
		{playlistToolInput{"id": track, "type": "track", "weight": 0}, tool.CodeInvalidInput},
	} {
		c.failure(t, "similar_tracks", playlistToolInput{"seeds": []playlistToolInput{seeds[0], tc.seed}}, tc.code)
	}
	pending, err := json.Marshal(playlistToolInput{"seeds": []playlistToolInput{seeds[0], {"type": "track", "id": f.tracks["Finale"]}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err = c.reg.Invoke(ctx, c.caller, "similar_tracks", pending)
	var failure *tool.Error
	if !errors.As(err, &failure) || failure.Code != "sonic_pending" || !strings.Contains(failure.Message, "种子还在分析") || ctx.Err() != nil {
		t.Fatalf("等待未分析种子：%v，上下文 %v", err, ctx.Err())
	}
	many := slices.Repeat(seeds[:1], 10)
	ok := c.page(t, "similar_tracks", playlistToolInput{"seeds": many, "count": 100})
	if ok.Matched != 5 || len(ok.Tracks) == 0 {
		t.Fatal(ok)
	}
	c.failure(t, "similar_tracks", playlistToolInput{"seeds": append(many, seeds[0])}, tool.CodeInvalidInput)
	c.failure(t, "similar_tracks", playlistToolInput{"seeds": seeds, "count": 101}, tool.CodeInvalidInput)
}

func checkPlaylistDraft(t *testing.T, c playlistToolClient, f *subsonicBrowseFixture) {
	t.Helper()
	a, b := f.tracks["Maple Song"], f.tracks["Deluxe Bonus"]
	mustExec(t, f.app, `UPDATE tracks SET duration_seconds=CASE WHEN id=$1 THEN 20.5 END WHERE id IN ($1,$2)`, a, b)
	title, note := strings.Repeat("雨", 100), strings.Repeat("🎵", 300)
	args := playlistToolInput{"title": title, "note": note, "track_ids": []string{strings.ToUpper(b), a, b}}
	var d recommend.PlaylistDraft
	c.read(t, "draft_playlist", args, &d)
	if !uuid.Valid(d.ID) || d.Count != 2 || d.Duration != 20.5 || d.Title != title || d.Note != note || !slices.Equal(d.IDs, []string{b, a}) {
		t.Fatal(d)
	}
	args["draft_id"] = strings.ToUpper(d.ID)
	args["track_ids"] = slices.Repeat([]string{a}, 200)
	var revised recommend.PlaylistDraft
	c.read(t, "draft_playlist", args, &revised)
	if revised.ID != d.ID || !slices.Equal(revised.IDs, []string{a}) || revised.Duration != 20.5 || revised.Count != 1 {
		t.Fatal(revised)
	}
	for _, tc := range []struct {
		field string
		value any
	}{
		{"track_ids", slices.Repeat([]string{a}, 201)}, {"track_ids", []string{}}, {"title", title + "曲"}, {"title", " "}, {"note", note + "。"}, {"draft_id", strings.Repeat("g", 36)},
	} {
		invalid := playlistToolInput{"title": title, "note": note, "track_ids": []string{a}}
		invalid[tc.field] = tc.value
		c.failure(t, "draft_playlist", invalid, tool.CodeInvalidInput)
	}
	missing, disabled, unrenderable, unknown := f.tracks["Finale"], f.tracks["Cue Two"], f.tracks["Blue Song"], uuid.New()
	root := uuid.New()
	mustExec(t, f.app, `INSERT INTO library_roots(id,path,status,revision) VALUES ($1,$2,'disabled',1)`, root, filepath.Join(f.app.allowedRoot, "inactive"))
	mustExec(t, f.app, `UPDATE tracks SET source_root_id=$1 WHERE id=$2`, root, disabled)
	mustExec(t, f.app, `UPDATE tracks SET source_status='missing' WHERE id=$1`, missing)
	mustExec(t, f.app, `UPDATE tracks SET codec='unsupported' WHERE id=$1`, unrenderable)
	msg := c.failure(t, "draft_playlist", playlistToolInput{"title": "失效", "track_ids": []string{missing, a, disabled, unrenderable, unknown, missing}}, tool.CodeTargetNotFound)
	for _, id := range []string{missing, disabled, unrenderable, unknown} {
		if strings.Count(msg, id) != 1 {
			t.Fatalf("错误缺少或重复编号 %s：%s", id, msg)
		}
	}
	if strings.Contains(msg, a) {
		t.Fatal(msg)
	}
	page := c.page(t, "find_tracks", playlistToolInput{"exclude_track_ids": []string{a}})
	want := []string{f.tracks["Overture"], f.tracks["Duet & Guests"], f.tracks["Cue One"], unrenderable}
	got := playlistPageIDs(page)
	slices.Sort(got)
	slices.Sort(want)
	if page.Matched != len(want) || !slices.Equal(got, want) {
		t.Fatalf("有效代表版：%v，期望 %v", page, want)
	}

	mustExec(t, f.app, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,source_kind,codec,observed_at,duration_seconds)
 SELECT ('ab000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid, t.medium_id, n+1,'合成曲目 '||n,t.artist,t.source_root_id,'bulk/'||n||'.flac','present','flac_vorbis_comment','flac',now(),1.5
 FROM tracks t CROSS JOIN generate_series(1,200) n WHERE t.id=$1`, a)
	ids := make([]string, 200)
	for i := range ids {
		ids[i] = fmt.Sprintf("ab000000-0000-4000-8000-%012d", 200-i)
	}
	args["track_ids"] = ids
	res, err := c.invoke(t, "draft_playlist", args)
	if err != nil || res.Truncated || len(res.Output) >= 64<<10 {
		t.Fatalf("满额草稿：%d 字节，截断 %t，错误 %v", len(res.Output), res.Truncated, err)
	}
	var full recommend.PlaylistDraft
	if err = json.Unmarshal(res.Output, &full); err != nil || full.Count != 200 || full.Duration != 300 || !slices.Equal(full.IDs, ids) {
		t.Fatalf("满额草稿曲序或汇总错误：%+v，%v", full, err)
	}
}
