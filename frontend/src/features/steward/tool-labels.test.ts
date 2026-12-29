import { AudioWaveform, Ban, Link2, ListFilter, ListMusic, Merge, Tags, Wrench } from "lucide-react";
import { describe, expect, it } from "vitest";
import { applyLocale } from "../../shared/i18n";
import { draftOutput, draftTitle } from "../../test/steward-draft-data";
import { NATIVE_SEARCH } from "./run/reduce";
import type { PlanItemDTO } from "./api/decoders";
import { domainOf, planItemViewOf, toolArgumentOf, toolCountOf, toolDataScopeOf, toolFailureOf, toolLabelOf, toolResultOf, toolSourcesOf, toolWritesOf } from "./tool-labels";

// 后端登记的 16 个只读工具（合同第 3 节）、C5 的播放、播放历史、收藏与歌单工具，以及 C6 的曲库与艺人治理工具。
const tools = [
  "search_library", "list_albums", "get_album", "get_release", "get_track", "list_artists", "get_artist", "list_artist_albums",
  "list_artist_tracks", "get_release_evidence", "list_release_issues", "get_release_issues", "list_scans", "get_scan_report",
  "get_scan_status", "list_operations",
  "get_playback", "get_queue", "control_playback", "play_tracks", "edit_queue", "set_play_mode", "transfer_playback", "set_device_volume",
  "list_play_history", "list_recent_releases", "delete_play_history_item",
  "list_favorites", "list_playlists", "get_playlist", "set_favorite", "create_playlist", "rename_playlist", "delete_playlist",
  "add_playlist_tracks", "remove_playlist_track", "move_playlist_track",
  "correct_release", "change_release_group", "set_default_release", "review_release_issue", "preview_release_claim", "claim_release",
  "merge_artists", "preview_artist_split", "split_artist", "rename_artist", "ignore_artist_candidate", "revert_operation",
  "web_search", "fetch_page", "search_music_metadata", "get_music_metadata", NATIVE_SEARCH,
  "remember", "forget", "list_memories",
  "list_library_directory", "read_library_file", "load_skill", "match_release_external", "regroup_local_files",
];

describe("工具的中文名称", () => {
  it("登记的工具都有中文名与专门的图标", () => {
    for (const name of tools) {
      const label = toolLabelOf(name);
      expect(label.label).not.toBe(name);
      expect(label.icon).not.toBe(Wrench);
    }
  });

  it("未登记的工具名原样显示", () => {
    expect(toolLabelOf("future_tool")).toEqual({ label: "future_tool", icon: Wrench });
  });
});

describe("主要参数", () => {
  it("优先取输入里的搜索词", () => {
    expect(toolArgumentOf("search_library", { q: "Furtwängler", type: "artists" }, { title: "别的" })).toBe("Furtwängler");
  });

  it.each([
    [{ title: "Beethoven Symphony No.9" }, "Beethoven Symphony No.9"],
    [{ name: "威廉·富特文格勒" }, "威廉·富特文格勒"],
    [{ representative: { title: "Bayreuth 1951" } }, "Bayreuth 1951"],
    [{ artist: { name: "卡拉扬" } }, "卡拉扬"],
    [{ playlist: { name: "睡前" } }, "睡前"],
  ])("没有搜索词时取结果里对象的标题 %j", (output, expected) => {
    expect(toolArgumentOf("get_album", { id: "x" }, output)).toBe(expected);
  });

  it("都没有（或结果被截断成字符串）时不显示", () => {
    expect(toolArgumentOf("get_album", { id: "x" }, { items: [] })).toBeNull();
    expect(toolArgumentOf("get_album", { id: "x" }, "{\"title\":\"被截断")).toBeNull();
    expect(toolArgumentOf("search_library", { q: "  " }, null)).toBeNull();
  });

  it.each([
    ["control_playback", { action: "pause", zone_id: "z" }, "暂停"],
    ["control_playback", { action: "next" }, "下一首"],
    ["play_tracks", { placement: "end", release_id: "r" }, "加到队尾"],
    ["play_tracks", { placement: "next", track_ids: ["a"] }, "下一首播放"],
    ["edit_queue", { action: "clear" }, "清空"],
    ["set_play_mode", { mode: "repeat_one" }, "单曲循环"],
    ["set_device_volume", { volume: 0.4, muted: false }, "音量 40%"],
    ["set_device_volume", { muted: true }, "静音"],
    ["list_favorites", { kind: "album" }, "专辑"],
    ["set_favorite", { kind: "track", target_id: "t", favorited: true }, "曲目"],
    ["create_playlist", { name: "睡前" }, "睡前"],
    ["rename_playlist", { playlist_id: "p", name: "新名字" }, "新名字"],
    ["correct_release", { release_id: "r", changes: { title: { mode: "set", value: "x" }, year: { mode: "clear" } } }, "标题、年份"],
    ["change_release_group", { release_id: "r", action: "detach" }, "移出为独立专辑"],
    ["set_default_release", { group_id: "g", release_id: null }, "恢复为自动选择"],
    ["review_release_issue", { release_id: "r", issue: "grouping", action: "unreview" }, "取消核对"],
    ["rename_artist", { artist_id: "a", mode: "set", name: "威廉·富特文格勒" }, "威廉·富特文格勒"],
    ["rename_artist", { artist_id: "a", mode: "auto" }, "恢复为最常见的写法"],
    ["ignore_artist_candidate", { artist_id: "a", ignored: false }, "恢复提示"],
  ])("%s 的主要参数取自输入 %j", (name, input, expected) => {
    expect(toolArgumentOf(name, input, { title: "别的" })).toBe(expected);
  });

  it("工具自己的规则取不到时回到通用规则", () => {
    expect(toolArgumentOf("control_playback", { action: "unknown" }, { title: "Presto" })).toBe("Presto");
    expect(toolArgumentOf("delete_playlist", { playlist_id: "p" }, { name: "旧歌单" })).toBe("旧歌单");
  });
});

describe("结果数量", () => {
  it("取 pagination.total，没有分页时取 items 的长度", () => {
    expect(toolCountOf("list_albums", {}, { items: [1, 2], pagination: { total: 31 } })).toBe("31 张");
    expect(toolCountOf("list_operations", {}, { items: [1, 2, 3] })).toBe("3 条");
    expect(toolCountOf("list_artists", {}, { pagination: { total: 12_345 } })).toBe("12,345 位");
  });

  it("搜索按类型给单位", () => {
    expect(toolCountOf("search_library", { q: "a", type: "artists" }, { pagination: { total: 2 } })).toBe("2 位");
    expect(toolCountOf("search_library", { q: "a", type: "tracks" }, { pagination: { total: 9 } })).toBe("9 首");
  });

  it("总数只是下界时写成“1,000+”，精确或没有说明时照原数", () => {
    const albums = (total: number, relation?: string) => toolCountOf("list_albums", { q: "a" }, { items: [], pagination: { total, ...(relation === undefined ? {} : { total_relation: relation }) } });
    expect(albums(1000, "gte")).toBe("1,000+ 张");
    expect(albums(1000, "eq")).toBe("1,000 张");
    expect(albums(1000)).toBe("1,000 张");
    expect(toolCountOf("search_library", { q: "a", type: "tracks" }, { pagination: { total: 1000, total_relation: "gte" } })).toBe("1,000+ 首");
    try {
      applyLocale("en", "en");
      expect(albums(1000, "gte")).toBe("1,000+ albums");
      expect(albums(1, "eq")).toBe("1 album");
      expect(albums(2)).toBe("2 albums");
    } finally {
      applyLocale("system", "zh-CN");
    }
  });

  it("没有单位的工具、没有数量的结果、截断的结果都不显示", () => {
    expect(toolCountOf("get_track", {}, { items: [1] })).toBeNull();
    expect(toolCountOf("list_albums", {}, { title: "x" })).toBeNull();
    expect(toolCountOf("list_albums", {}, "{\"items\":[")).toBeNull();
    expect(toolCountOf("future_tool", {}, { items: [1] })).toBeNull();
  });
});

describe("结果说明", () => {
  it.each([
    ["set_favorite", { favorited: true }, {}, "已收藏"],
    ["set_favorite", { favorited: false }, {}, "已取消收藏"],
    ["set_favorite", {}, { favorited: true }, "已收藏"],
    ["play_tracks", { track_ids: ["a", "b", "c"] }, {}, "3 首"],
    ["add_playlist_tracks", { playlist_id: "p", track_ids: ["a", "b"] }, {}, "2 首"],
    ["create_playlist", { name: "x" }, {}, "已新建"],
    ["delete_play_history_item", { track_id: "t" }, {}, "已删除"],
    ["list_play_history", {}, { pagination: { total: 42 } }, "42 首"],
    ["list_favorites", { kind: "artist" }, { items: [1, 2] }, "2 位"],
    ["list_playlists", {}, { pagination: { total: 3 } }, "3 个"],
    ["correct_release", {}, { operation_id: "o" }, "已修改"],
    ["review_release_issue", { action: "review" }, {}, "已核对"],
    ["merge_artists", {}, {}, "已合并"],
    ["ignore_artist_candidate", { ignored: true }, {}, "已忽略"],
    ["revert_operation", {}, {}, "已撤销"],
  ])("%s %j %j → %s", (name, input, output, expected) => {
    expect(toolResultOf(name, input, output)).toBe(expected);
  });

  it("播放控制没有结果说明", () => {
    expect(toolResultOf("control_playback", { action: "pause" }, {})).toBeNull();
  });
});

describe("选歌与歌单草稿工具", () => {
  const first = "00000000-0000-4000-8000-000000000001";
  const second = "00000000-0000-4000-8000-000000000002";
  const tracks = [{ track_id: first, title: "合成雨声" }];

  it.each([
    { name: "list_sound_tags", label: "查看声音标签", icon: Tags, output: { genre: [], mood: [{ key: "instrumental", count: 12 }], theme: [], instrument: [] }, result: null },
    { name: "find_tracks", label: "按条件筛选曲目", icon: ListFilter, output: { tracks, matched_count: 4 }, result: "4 首" },
    { name: "similar_tracks", label: "找相似曲目", icon: AudioWaveform, output: { tracks, matched_count: 4 }, result: "1 首" },
    { name: "draft_playlist", label: "生成歌单草稿", icon: ListMusic, output: draftOutput([first, second]), result: "2 首" },
  ])("$name 显示专用名称、图标和结果", ({ name, label, icon, output, result }) => {
    expect(toolLabelOf(name)).toEqual({ label, icon });
    expect(toolResultOf(name, {}, output)).toBe(result);
  });

  it("草稿工具的主要参数取输入标题", () => {
    expect(toolArgumentOf("draft_playlist", { title: draftTitle }, { title: "另一标题" })).toBe(draftTitle);
  });
});

describe("工具改动的个人数据", () => {
  it.each([
    ["set_favorite", "favorites"],
    ["create_playlist", "playlists"],
    ["rename_playlist", "playlists"],
    ["delete_playlist", "playlists"],
    ["add_playlist_tracks", "playlists"],
    ["remove_playlist_track", "playlists"],
    ["move_playlist_track", "playlists"],
    ["delete_play_history_item", "history"],
    ["correct_release", "catalog"],
    ["change_release_group", "catalog"],
    ["set_default_release", "catalog"],
    ["review_release_issue", "catalog"],
    ["claim_release", "catalog"],
    ["revert_operation", "catalog"],
    ["merge_artists", "artists"],
    ["split_artist", "artists"],
    ["rename_artist", "artists"],
    ["ignore_artist_candidate", "artists"],
  ] as const)("%s → %s", (name, scope) => {
    expect(toolDataScopeOf(name)).toBe(scope);
  });

  it("只读与播放类工具不刷新", () => {
    for (const name of ["list_favorites", "get_playlist", "list_play_history", "control_playback", "play_tracks", "edit_queue", "list_albums", "preview_release_claim", "preview_artist_split", "future_tool"]) {
      expect(toolDataScopeOf(name)).toBeNull();
    }
  });
});

describe("只读与改动", () => {
  it("播放控制、收藏、歌单与历史的写入、曲库与艺人的治理是改动类；只读工具（含两个预览）与未登记的工具不是", () => {
    for (const name of ["control_playback", "play_tracks", "edit_queue", "set_play_mode", "transfer_playback", "set_device_volume", "set_favorite", "create_playlist", "move_playlist_track", "delete_play_history_item"]) {
      expect(toolWritesOf(name)).toBe(true);
    }
    for (const name of ["correct_release", "merge_artists", "revert_operation"]) expect(toolWritesOf(name)).toBe(true);
    for (const name of ["get_playback", "get_queue", "list_play_history", "list_favorites", "get_playlist", "list_albums", "preview_release_claim", "preview_artist_split", "future_tool"]) {
      expect(toolWritesOf(name)).toBe(false);
    }
  });
});

describe("失败原因", () => {
  it.each([
    ["not_found", "未找到"],
    ["permission_denied", "无权限"],
    ["cancelled", "已停止"],
    ["interrupted", "未完成"],
    ["token_limit", "未执行"],
    ["zone_offline", "分区不在线"],
    ["renderer_unavailable", "没有可用的输出"],
    ["revision_conflict", "内容已被修改"],
    ["declined_by_user", "未选择此项"],
    ["not_executed", "未执行"],
    ["queue_full", "队列已满"],
    ["volume_fixed", "此设备无法调节音量"],
    ["playlist_limit_reached", "歌单数量已到上限"],
    ["playlist_track_limit_reached", "歌单曲目已到上限"],
    ["no_playable_tracks", "没有可播放的曲目"],
    ["tool_execution_failed", "失败"],
    [null, "失败"],
  ] as const)("%s → %s", (code, text) => {
    expect(toolFailureOf(code)).toBe(text);
  });
});

describe("联网（C8）", () => {
  it("只显示域名，不显示路径与查询串；不是 http、https 的地址没有域名", () => {
    expect(domainOf("https://www.example.org/path?token=secret#x")).toBe("example.org");
    expect(domainOf("http://music.example.com:8080/a")).toBe("music.example.com");
    expect(domainOf("javascript:alert(1)")).toBeNull();
    expect(domainOf("不是地址")).toBeNull();
  });

  it("搜索显示查询词与结果条数，结果列出标题与地址；模型自带的搜索相同", () => {
    const output = { results: [{ title: "Bayreuth 1951", url: "https://example.org/a", snippet: "…" }, { title: "", url: "https://b.example.com/x" }, { title: "没有地址" }] };
    for (const name of ["web_search", NATIVE_SEARCH]) {
      expect(toolArgumentOf(name, { q: "贝九 拜罗伊特", max_results: 5 }, output)).toBe("贝九 拜罗伊特");
      expect(toolResultOf(name, {}, output)).toBe("3 条结果");
      expect(toolSourcesOf(name, output)).toEqual([
        { title: "Bayreuth 1951", url: "https://example.org/a" },
        { title: "", url: "https://b.example.com/x" },
      ]);
    }
    expect(toolSourcesOf("list_albums", output)).toEqual([]);
    expect(toolSourcesOf("web_search", "截断的文字")).toEqual([]);
    expect(toolLabelOf(NATIVE_SEARCH).label).toBe("联网搜索（模型自带）");
  });

  it("读取网页显示访问的域名（跳转到别的域名时两个都写）与是否截断", () => {
    expect(toolArgumentOf("fetch_page", { url: "https://www.example.org/a?b=c" }, null)).toBe("example.org");
    expect(toolArgumentOf("fetch_page", { url: "https://a.example.org/" }, { final_url: "https://b.example.net/x", title: "页面标题" })).toBe("a.example.org → b.example.net");
    expect(toolArgumentOf("fetch_page", { url: "https://a.example.org/" }, { final_url: "https://a.example.org/x" })).toBe("a.example.org");
    expect(toolResultOf("fetch_page", {}, { truncated: false })).toBe("已读取");
    expect(toolResultOf("fetch_page", {}, { truncated: true })).toBe("已读取，过长的部分已截断");
  });

  it("MusicBrainz：搜索写种类与查询词，读取写条目的标题", () => {
    expect(toolArgumentOf("search_music_metadata", { entity: "release-group", query: "Kind of Blue", limit: 5 }, { results: [1, 2] })).toBe("专辑：Kind of Blue");
    expect(toolResultOf("search_music_metadata", {}, { results: [1, 2] })).toBe("2 条");
    expect(toolArgumentOf("get_music_metadata", { entity: "release", mbid: "x" }, { title: "Kind of Blue" })).toBe("Kind of Blue");
    expect(toolArgumentOf("get_music_metadata", { entity: "artist", mbid: "x" }, null)).toBe("艺人 x");
    const mbid = "00000000-0000-4000-8000-000000000003";
    const recovered = { retried: true, results: [{ mbid, title: "合成专辑", date: "2001" }] };
    expect(toolResultOf("search_music_metadata", {}, recovered)).toBe("补查完成 · 1 条");
    expect(toolSourcesOf("search_music_metadata", recovered, { entity: "release-group" })).toEqual([
      { title: "合成专辑 · 2001", url: `https://musicbrainz.org/release-group/${mbid}` },
    ]);
    const page = { metadata: { releases: [{ mbid, title: "合成专辑", country: "HK", barcode: "1234", media: [{ format: "CD", track_count: 12 }] }] }, retried: true };
    expect(toolSourcesOf("get_music_metadata", page, { entity: "release_group" })).toEqual([
      { title: "合成专辑 · HK · CD 12 首 · 条码 1234", url: `https://musicbrainz.org/release/${mbid}` },
    ]);
    expect(toolResultOf("search_music_metadata", {}, { ...recovered, from_cache: true, fetched_at: "2026-11-09T12:00:00Z" })).toContain("保存的信息");
    expect(toolWritesOf("fetch_page")).toBe(false);
    expect(toolDataScopeOf("web_search")).toBeNull();
  });

  it("联网的错误码有中文说明", () => {
    expect(toolFailureOf("fetch_blocked_address")).toBe("无法访问此地址");
    expect(toolFailureOf("fetch_blocked_port")).toBe("只能访问 80 和 443 端口");
    expect(toolFailureOf("fetch_unsupported_type")).toBe("不是文字网页");
    expect(toolFailureOf("searxng_json_disabled")).toBe("SearXNG 未启用 JSON 输出");
    expect(toolFailureOf("rate_limited")).toBe("请求过于频繁");
    expect(toolFailureOf("source_unavailable", "get_music_metadata")).toBe("本次查询未完成，需要时可以重新查询");
    expect(toolFailureOf("source_unavailable", "fetch_page")).toBe("信息来源暂时不可用");
    expect(toolFailureOf("source_incomplete")).toBe("来源返回的曲表或发行清单不完整");
  });
});

describe("记忆的工具（C10）", () => {
  it("记住：主要参数是记下的内容；新记一条与改写一条的结果不同；记住与删除之后刷新记忆", () => {
    expect(toolArgumentOf("remember", { content: "回答都用繁体" }, {})).toBe("回答都用繁体");
    expect(toolResultOf("remember", { content: "回答都用繁体" }, {})).toBe("已记下");
    expect(toolResultOf("remember", { content: "x", id: "00000000-0000-4000-8000-000000000001" }, {})).toBe("已改写");
    expect(toolResultOf("forget", { id: "00000000-0000-4000-8000-000000000001" }, {})).toBe("已删除");
    expect(toolDataScopeOf("remember")).toBe("memories");
    expect(toolDataScopeOf("forget")).toBe("memories");
    expect(toolDataScopeOf("list_memories")).toBeNull();
    expect(toolWritesOf("remember")).toBe(true);
    expect(toolCountOf("list_memories", {}, { items: [{}, {}], limit: 50, max_length: 500 })).toBe("2 条");
  });
});

const planItem = (patch: Partial<PlanItemDTO>): PlanItemDTO => ({
  id: "10000000-0000-4000-8000-000000000001",
  call_id: "call-1",
  tool: "merge_artists",
  target: "合成专辑",
  changes: [],
  revertible: true,
  ...patch,
});

describe("方案项的显示", () => {
  const matchChanges = (level: string) => [
    { field: "musicbrainz", before: null, after: { title: "合成外部专辑", artist: "合成艺人", date: "", country: "" } },
    { field: "matched_mbid", before: null, after: "00000000-0000-4000-8000-0000000000aa" },
    { field: "level", before: null, after: level },
  ];

  it.each([
    ["release_group", "匹配到 MusicBrainz 发行组", "发行组名称"],
    ["release", "匹配到 MusicBrainz 发行", "发行名称"],
    ["recording", "匹配到 MusicBrainz 录音", "录音名称"],
  ])("外部匹配按层级写全名称（%s），名称与编号是参数", (level, label, nameLabel) => {
    const view = planItemViewOf(planItem({ tool: "match_release_external", changes: matchChanges(level) }));
    expect(view.label).toBe(label);
    expect(view.icon).toBe(Link2);
    expect(view.changes).toEqual([]);
    expect(view.params).toEqual([
      { label: nameLabel, value: "合成外部专辑" },
      { label: "MusicBrainz 编号", value: "00000000-0000-4000-8000-0000000000aa" },
    ]);
  });

  it("外部匹配的其他字段改动照常列出", () => {
    const extra = { field: "title", before: "旧", after: "新" };
    const view = planItemViewOf(planItem({ tool: "match_release_external", changes: [...matchChanges("release"), extra] }));
    expect(view.changes).toEqual([extra]);
  });

  it("专用工具用登记的图标，接口工具用后端的图标键", () => {
    expect(planItemViewOf(planItem({})).icon).toBe(Merge);
    expect(planItemViewOf(planItem({ tool: "api_dismiss_match_conflict", label: "确认不对应", icon: "dismiss" })).icon).toBe(Ban);
    expect(planItemViewOf(planItem({ tool: "api_future", label: "未来接口" })).icon).toBeNull();
  });

  it("匹配结果按层级说明", () => {
    expect(toolResultOf("match_release_external", {}, { level: "release_group" })).toBe("已匹配到发行组");
  });
});
