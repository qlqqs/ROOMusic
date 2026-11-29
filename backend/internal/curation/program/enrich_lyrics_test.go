package program

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type lyricsLookupFixture struct {
	queries []sources.LyricsQuery
	exact   map[sources.LyricsQuery]sources.Lyrics
	search  map[sources.LyricsQuery][]sources.Lyrics
	failure map[sources.LyricsQuery]error
}

func (f *lyricsLookupFixture) LyricsFor(_ context.Context, q sources.LyricsQuery) (sources.Lyrics, error) {
	f.queries = append(f.queries, q)
	if err := f.failure[q]; err != nil {
		return sources.Lyrics{}, err
	}
	if item, ok := f.exact[q]; ok {
		return item, nil
	}
	return sources.Lyrics{}, sources.ErrNotFound
}

func (f *lyricsLookupFixture) SearchLyrics(_ context.Context, q sources.LyricsQuery) ([]sources.Lyrics, error) {
	f.queries = append(f.queries, q)
	return f.search[q], f.failure[q]
}

func TestInstrumentalTitleLyricsLookup(t *testing.T) {
	for _, tc := range []struct {
		instrumental bool
		titles       []string
	}{
		{true, []string{
			"Leaving (Instrumental) (Early Take)", "来信 (Inst.)", "来信（Off Vocal）", "来信 [off-vocal]",
			"来信 ［Karaoke］", "来信【Backing Track】", "来信 - 伴奏版", "来信（纯音乐）", "來信（純音樂）",
			"手紙～カラオケ～", "手紙-オフボーカル-", "手紙（オフ・ボーカル）", "手紙［インスト］",
			"手紙 [インストゥルメンタル]", "来信 (卡拉OK)",
		}},
		{false, []string{"Instrumentalist", "Leaving (Instrumentalist)", "Leaving (Instinct)", "Leaving Instrumental", "来信 (Live)", "伴奏者之歌"}},
	} {
		for _, title := range tc.titles {
			t.Run(title, func(t *testing.T) {
				const artist = "合成乐队"
				track := catalog.CurationTrack{EffectiveTitle: title, EffectiveArtist: artist, DurationSeconds: 100}
				if marked, gap := instrumentalTitle(title), lyricsGap(track); marked != tc.instrumental || gap == tc.instrumental {
					t.Errorf("器乐标记=%t，歌词缺口=%t，期望标记=%t", marked, gap, tc.instrumental)
				}
				query := sources.LyricsQuery{Title: title, Artist: artist, DurationSeconds: 100}
				finder := &lyricsLookupFixture{exact: map[sources.LyricsQuery]sources.Lyrics{
					query: {ID: "synthetic", Title: title, Artist: artist, DurationSeconds: 100, Plain: "合成歌词"},
				}}
				_, status, err := lookupLyrics(t.Context(), finder, catalog.CurationEvidence{}, track)
				if tc.instrumental {
					if err != nil || status != "no_match" || len(finder.queries) != 0 {
						t.Errorf("器乐曲应跳过查询，实际状态 %q，查询 %v，错误 %v", status, finder.queries, err)
					}
				} else if err != nil || status != "done" || !slices.Equal(finder.queries, []sources.LyricsQuery{query}) {
					t.Errorf("普通曲应照常查询，实际状态 %q，查询 %v，错误 %v", status, finder.queries, err)
				}
			})
		}
	}
}

func TestLyricsLookupFallback(t *testing.T) {
	const title, simplified = "風裡來信", "风里来信"
	const artist, convertedArtist = "Paper Harbor（紙港樂團）", "Paper Harbor（纸港乐团）"
	const album, edition = "潮汐郵局", "潮汐郵局 (Deluxe Edition)"
	track := catalog.CurationTrack{EffectiveTitle: title, EffectiveArtist: artist, DurationSeconds: 100}
	evidence := catalog.CurationEvidence{Title: edition}
	original := sources.LyricsQuery{Title: title, Artist: artist, Album: edition, DurationSeconds: 100}
	baseAlbum := sources.LyricsQuery{Title: title, Artist: artist, Album: album, DurationSeconds: 100}
	converted := sources.LyricsQuery{Title: simplified, Artist: convertedArtist, Album: album, DurationSeconds: 100}
	convertedSearch := sources.LyricsQuery{Title: simplified, Artist: convertedArtist}
	outer := sources.LyricsQuery{Title: title, Artist: "Paper Harbor", Album: album, DurationSeconds: 100}
	outerSearch := sources.LyricsQuery{Title: title, Artist: "Paper Harbor"}
	convertedOuter := sources.LyricsQuery{Title: simplified, Artist: "Paper Harbor", Album: album, DurationSeconds: 100}
	convertedOuterSearch := sources.LyricsQuery{Title: simplified, Artist: "Paper Harbor"}
	inner := sources.LyricsQuery{Title: title, Artist: "紙港樂團", Album: album, DurationSeconds: 100}
	innerSearch := sources.LyricsQuery{Title: title, Artist: "紙港樂團"}
	convertedInner := sources.LyricsQuery{Title: simplified, Artist: "纸港乐团", Album: album, DurationSeconds: 100}
	convertedInnerSearch := sources.LyricsQuery{Title: simplified, Artist: "纸港乐团"}
	originalSearch := sources.LyricsQuery{Title: title, Artist: artist}
	order := []sources.LyricsQuery{original, baseAlbum, converted, convertedSearch,
		outer, outerSearch, convertedOuter, convertedOuterSearch, inner, innerSearch,
		convertedInner, convertedInnerSearch, originalSearch}

	for _, tc := range []struct {
		name string
		last sources.LyricsQuery
	}{
		{"原样精确命中", original},
		{"去掉专辑版本后缀命中", baseAlbum},
		{"繁简转换后精确命中", converted},
		{"繁简转换后搜索命中", convertedSearch},
		{"括号外艺人命中", outer},
		{"括号内艺人和曲名转简后命中", convertedInner},
		{"最终原样搜索命中", originalSearch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 原样候选即使标题和艺人相符，时长超出容差也须继续回退。
			finder := &lyricsLookupFixture{exact: map[sources.LyricsQuery]sources.Lyrics{
				original: {ID: "too-long", Title: title, Artist: artist, DurationSeconds: 103, Plain: "另一版"},
			}}
			hit := sources.Lyrics{ID: "selected", Title: tc.last.Title, Artist: tc.last.Artist,
				DurationSeconds: 100, Plain: "潮水送来一封信。"}
			if tc.last.DurationSeconds == 0 {
				finder.search = map[sources.LyricsQuery][]sources.Lyrics{tc.last: {hit}}
			} else {
				finder.exact[tc.last] = hit
			}

			choice, status, err := lookupLyrics(t.Context(), finder, evidence, track)
			if err != nil || status != "done" || choice.id != hit.ID || choice.text != hit.Plain {
				t.Errorf("歌词查询得到 %s、%q、%q、%v，期望 done、%q、%q", status, choice.id, choice.text, err, hit.ID, hit.Plain)
			}
			want := order[:slices.Index(order, tc.last)+1]
			if !slices.Equal(finder.queries, want) {
				t.Errorf("查询顺序得到 %+v，期望 %+v", finder.queries, want)
			}
		})
	}

	t.Run("搜索发现正文冲突即停止", func(t *testing.T) {
		finder := &lyricsLookupFixture{search: map[sources.LyricsQuery][]sources.Lyrics{
			convertedSearch: {
				{ID: "1", Title: simplified, Artist: convertedArtist, DurationSeconds: 100, Plain: "潮水送来一封信"},
				{ID: "2", Title: simplified, Artist: convertedArtist, DurationSeconds: 100, Plain: "潮水带走一封信"},
			},
		}}
		choice, status, err := lookupLyrics(t.Context(), finder, evidence, track)
		if err != nil || status != "uncertain" || choice.id != "" || !slices.Equal(finder.queries, order[:4]) {
			t.Fatalf("正文冲突得到 %s、%q、%v，查询 %+v", status, choice.id, err, finder.queries)
		}
	})

	t.Run("来源暂时错误交回队列", func(t *testing.T) {
		finder := &lyricsLookupFixture{failure: map[sources.LyricsQuery]error{converted: sources.ErrTryLater}}
		choice, status, err := lookupLyrics(t.Context(), finder, evidence, track)
		if !errors.Is(err, sources.ErrTryLater) || status != "" || choice.id != "" || !slices.Equal(finder.queries, order[:3]) {
			t.Fatalf("暂时错误得到 %s、%q、%v，查询 %+v", status, choice.id, err, finder.queries)
		}
	})

	t.Run("普通专辑名保留且相同写法只查一次", func(t *testing.T) {
		track := catalog.CurationTrack{EffectiveTitle: "海边来信", EffectiveArtist: "纸港乐团", DurationSeconds: 100}
		evidence := catalog.CurationEvidence{Title: "海边邮局 (Archive Notes)"}
		finder := &lyricsLookupFixture{}
		choice, status, err := lookupLyrics(t.Context(), finder, evidence, track)
		want := []sources.LyricsQuery{
			{Title: "海边来信", Artist: "纸港乐团", Album: "海边邮局 (Archive Notes)", DurationSeconds: 100},
			{Title: "海边来信", Artist: "纸港乐团"},
		}
		if err != nil || status != "no_match" || choice.id != "" || !slices.Equal(finder.queries, want) {
			t.Fatalf("未命中得到 %s、%q、%v，查询 %+v，期望查询 %+v", status, choice.id, err, finder.queries, want)
		}
	})
}

func TestLyricsEquivalentBodies(t *testing.T) {
	track := catalog.CurationTrack{EffectiveTitle: "夜间气象", EffectiveArtist: "纸港乐团", DurationSeconds: 100}
	plain := sources.Lyrics{ID: "plain", Title: "夜间气象", Artist: "纸港乐团", DurationSeconds: 100,
		Plain: "夜风来了，\n留一盏灯。"}
	for _, tc := range []struct {
		name, base, plain, synced, wantStatus, wantID, wantText string
	}{
		{
			name: "只差中英文标点", base: plain.Plain, plain: "夜风来了!\n留一盏灯?",
			wantStatus: "done", wantID: "plain", wantText: plain.Plain,
		},
		{
			name: "折叠大小写和空白", base: "Straße leuchtet", plain: "STRASSE\n\tleuchtet",
			wantStatus: "done", wantID: "plain", wantText: "Straße leuchtet",
		},
		{
			name: "从同步歌词提取正文且保留时间戳", base: plain.Plain, synced: "[00:01]夜风来了！\n[00:03]留一盏灯。",
			wantStatus: "done", wantID: "other", wantText: "[00:01]夜风来了！\n[00:03]留一盏灯。",
		},
		{
			name: "纯文本字段用于判重并保存同步歌词", base: plain.Plain, plain: "夜风来了\n留一盏灯",
			synced:     "[00:01]夜风来了\n[00:02]留一盏灯\n[00:03]留一盏灯",
			wantStatus: "done", wantID: "other", wantText: "[00:01]夜风来了\n[00:02]留一盏灯\n[00:03]留一盏灯",
		},
		{
			name: "相近版本只差一字仍不确定", base: plain.Plain, synced: "[00:01]夜风来了！\n[00:03]留两盏灯。",
			wantStatus: "uncertain",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, second := plain, plain
			first.Plain = tc.base
			second.ID, second.Plain, second.Synced = "other", tc.plain, tc.synced
			choice, status := chooseLyrics(track, []sources.Lyrics{first, second})
			if status != tc.wantStatus || choice.id != tc.wantID || choice.text != tc.wantText {
				t.Fatalf("正文判重得到 %s、%q、%q，期望 %s、%q、%q", status, choice.id, choice.text, tc.wantStatus, tc.wantID, tc.wantText)
			}
		})
	}
}

func TestLyricsPreferActualTimestamps(t *testing.T) {
	track := catalog.CurationTrack{EffectiveTitle: "夜间气象", EffectiveArtist: "纸港乐团", DurationSeconds: 100}
	timed := sources.Lyrics{ID: "timed", Title: "夜间气象", Artist: "纸港乐团", DurationSeconds: 100,
		Synced: "[00:01]留一盏灯。"}
	untimed := timed
	untimed.ID, untimed.Synced = "untimed", "留一盏灯。"

	choice, status := chooseLyrics(track, []sources.Lyrics{untimed, timed})
	if status != "done" || choice.id != timed.ID || choice.text != timed.Synced {
		t.Fatalf("无时间戳的候选排在前面时得到 %s、%q、%q，期望 done、%q、%q", status, choice.id, choice.text, timed.ID, timed.Synced)
	}
}
