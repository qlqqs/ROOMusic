import { describe, expect, it } from "vitest";
import type { ReleaseMediumDTO } from "./api/decoders";
import { albumArtistOf, artistNameJoiners, versionLabelOf, albumMeta, creditsText, fieldLayerLabel, fieldLayerOf, formatReleaseDate, groupCredits, mediaText, mediumHeading, regionName, releaseFacts, totalDuration } from "./format";

describe("albumMeta", () => {
  it("年份、碟数（多于一张才写）与曲目数，用间隔号连接，写法与详情页概况相同", () => {
    expect(albumMeta({ year: 1998, medium_count: 2, track_count: 3 })).toBe("1998 · 2 张碟 · 3 首");
    expect(albumMeta({ year: 2001, medium_count: 1, track_count: 1 })).toBe("2001 · 1 首");
  });

  it("年份未知就省略，不写占位", () => {
    expect(albumMeta({ year: null, medium_count: 1, track_count: 12 })).toBe("12 首");
  });

  it("数量按中文习惯加千位分隔符", () => {
    expect(albumMeta({ year: null, medium_count: 12, track_count: 1234 })).toBe("12 张碟 · 1,234 首");
  });
});

describe("albumArtistOf", () => {
  it("优先专辑艺人，没有时用艺人", () => {
    expect(albumArtistOf({ album_artist: "柏林爱乐", artist: "卡拉扬" })).toBe("柏林爱乐");
    expect(albumArtistOf({ album_artist: null, artist: "Glenn Gould" })).toBe("Glenn Gould");
  });
});

function medium(durations: (number | null)[]): ReleaseMediumDTO {
  return {
    id: "00000000-0000-4000-8000-000000000001",
    position: 1,
    title: "Medium",
    tracks: durations.map((duration, index) => ({
      id: `00000000-0000-4000-8000-${String(index + 1).padStart(12, "0")}`,
      title: `Track ${index + 1}`,
      artist: "Artist",
      artist_refs: [],
      position: index + 1,
      source: "a.flac",
      source_kind: "flac_vorbis_comment",
      duration_seconds: duration,
      codec: null,
      bit_depth: null,
      sample_rate: null,
      channels: null,
      bitrate: null,
      cue: null,
      credits: [],
      work: null,
      works: [],
      field_layers: {},
    })),
  };
}

describe("totalDuration", () => {
  it("跨介质求和", () => {
    expect(totalDuration([medium([100, 200]), medium([50.5])])).toBe(350.5);
  });

  it("有一首曲目时长未知，或者没有曲目，总时长就是未知", () => {
    expect(totalDuration([medium([100, null])])).toBeNull();
    expect(totalDuration([medium([100]), medium([null])])).toBeNull();
    expect(totalDuration([medium([])])).toBeNull();
    expect(totalDuration([])).toBeNull();
  });
});

describe("mediumHeading", () => {
  it("默认的介质标题不重复写，自己的标题附在碟号后面", () => {
    expect(mediumHeading({ position: 2, title: "Medium" }, 1)).toBe("第 2 张");
    expect(mediumHeading({ position: 1, title: "" }, 0)).toBe("第 1 张");
    expect(mediumHeading({ position: 1, title: "  " }, 0)).toBe("第 1 张");
    expect(mediumHeading({ position: 3, title: "Bonus Disc" }, 2)).toBe("第 3 张 · Bonus Disc");
  });

  it("碟号缺失（0）时用顺序", () => {
    expect(mediumHeading({ position: 0, title: "Medium" }, 4)).toBe("第 5 张");
  });
});

describe("署名", () => {
  const credits = [
    { role: "composer", name: "甲" },
    { role: "conductor", name: "丙" },
    { role: "composer", name: "乙" },
    { role: "mixer", name: "丁" },
  ];

  it("按角色归并，保持出现顺序", () => {
    expect(groupCredits(credits)).toEqual([
      { role: "composer", names: ["甲", "乙"] },
      { role: "conductor", names: ["丙"] },
      { role: "mixer", names: ["丁"] },
    ]);
  });

  it("文字形式：已知角色给中文名，未知角色原样，分号分隔", () => {
    expect(creditsText(credits)).toBe("作曲：甲、乙；指挥：丙；mixer：丁");
    expect(creditsText([])).toBe("");
  });
});

describe("releaseFacts", () => {
  const empty = { label: null, catalog_number: null, barcode: null, edition: null, source_type: null, media_type: null };

  it("没有值（或只有空白）的条目不列出", () => {
    expect(releaseFacts(empty)).toEqual([]);
    expect(releaseFacts({ ...empty, label: "  " })).toEqual([]);
  });

  it("按固定顺序列出有值的条目；流派写在页头的概况里，这里不重复", () => {
    expect(
      releaseFacts({ label: "L", catalog_number: "C-1", barcode: "012", edition: "Remastered", source_type: "CD", media_type: "CD" }),
    ).toEqual([
      { label: "厂牌", value: "L", field: "label" },
      { label: "编号", value: "C-1", field: "catalog_number" },
      { label: "条码", value: "012", field: "barcode" },
      { label: "版本说明", value: "Remastered", field: "edition" },
      { label: "介质", value: "CD", field: "media_type" },
    ]);
  });

  it("专辑类型写在第一行，主副类型按 MusicBrainz 的写法用“ + ”连接；没有类型（或旧接口没有这个键）时不列", () => {
    expect(releaseFacts({ ...empty, album_types: ["Album", "Compilation", "Live"], label: "L" })).toEqual([
      { label: "类型", value: "Album + Compilation + Live", field: "album_type" },
      { label: "厂牌", value: "L", field: "label" },
    ]);
    expect(releaseFacts({ ...empty, album_types: ["EP"] })).toEqual([{ label: "类型", value: "EP", field: "album_type" }]);
    expect(releaseFacts({ ...empty, album_types: [] })).toEqual([]);
  });

  it("发行日期只在比年份细时列出；首发日期与发行日期相同（不是再版）时不列；地区写中文名", () => {
    expect(releaseFacts({ ...empty, release_date: "2021-05-14", first_release_date: "1998", country: "JP" })).toEqual([
      { label: "发行日期", value: "2021 年 5 月 14 日", field: "release_date" },
      { label: "首发日期", value: "1998 年", field: "first_release_date" },
      { label: "地区", value: "日本", field: "country" },
    ]);
    expect(releaseFacts({ ...empty, release_date: "2021", first_release_date: "2021" })).toEqual([]);
    expect(releaseFacts({ ...empty, release_date: "2021-05", first_release_date: "2021-05" })).toEqual([
      { label: "发行日期", value: "2021 年 5 月", field: "release_date" },
    ]);
  });

  it("来源类型与介质类型显示名相同时只列一行“介质”，字段记介质类型；不同时分两行", () => {
    expect(releaseFacts({ ...empty, source_type: "web", media_type: "web" })).toEqual([{ label: "介质", value: "Digital Media", field: "media_type" }]);
    // 写法不同但同属数字版（扫描值与标签原文），显示名相同，也合并。
    expect(releaseFacts({ ...empty, source_type: "web", media_type: "Digital Media" })).toEqual([{ label: "介质", value: "Digital Media", field: "media_type" }]);
    expect(releaseFacts({ ...empty, source_type: "vinyl", media_type: "web" })).toEqual([
      { label: "来源类型", value: "Vinyl", field: "source_type" },
      { label: "介质类型", value: "Digital Media", field: "media_type" },
    ]);
  });

  it("只有其中一项有值时，用它自己的名称", () => {
    expect(releaseFacts({ ...empty, source_type: "cd" })).toEqual([{ label: "来源类型", value: "CD", field: "source_type" }]);
    expect(releaseFacts({ ...empty, media_type: "sacd" })).toEqual([{ label: "介质类型", value: "SACD", field: "media_type" }]);
  });
});

describe("mediaText", () => {
  it("扫描归一的值与常见标签原文按 MusicBrainz 写法显示，不区分大小写", () => {
    expect(["web", "WEB", "WEB-DL", "web_dl", "webdl", "download", "Digital", "digital media"].map(mediaText)).toEqual(Array(8).fill("Digital Media"));
    expect(["cd", "CD", "Compact Disc"].map(mediaText)).toEqual(["CD", "CD", "CD"]);
    expect(["vinyl", "LP"].map(mediaText)).toEqual(["Vinyl", "Vinyl"]);
    expect(mediaText("sacd")).toBe("SACD");
    expect(["dvd", "bluray", "cassette"].map(mediaText)).toEqual(["DVD", "Blu-ray", "Cassette"]);
  });

  it("不认识的原文原样显示", () => {
    expect(mediaText("Hybrid SACD")).toBe("Hybrid SACD");
    expect(mediaText("Cassette")).toBe("Cassette");
  });
});

describe("fieldLayerOf", () => {
  it("按统一字段名取显示层；页面上的“艺人”“类型”换成专辑艺人与 album_types", () => {
    const layers = { album_artist: { layer: "manual" as const }, album_types: { layer: "model" as const }, label: { layer: "external" as const, source: "musicbrainz" } };
    expect(fieldLayerOf(layers, "label")).toEqual({ layer: "external", source: "musicbrainz" });
    expect(fieldLayerOf(layers, "artist")).toEqual({ layer: "manual" });
    expect(fieldLayerOf(layers, "album_type")).toEqual({ layer: "model" });
    expect(fieldLayerOf(layers, "year")).toBeUndefined();
  });

  it("来源标记的文字：外部层写来源名，扫描值不加标记", () => {
    expect(fieldLayerLabel({ layer: "manual" })).toBe("人工修改");
    expect(fieldLayerLabel({ layer: "external", source: "musicbrainz" })).toBe("来自 MusicBrainz");
    expect(fieldLayerLabel({ layer: "external", source: "" })).toBe("来自 外部信息");
    expect(fieldLayerLabel({ layer: "model" })).toBe("模型修正");
    expect(fieldLayerLabel({ layer: "program" })).toBe("程序推断");
    expect(fieldLayerLabel({ layer: "scan" })).toBeUndefined();
  });
});

describe("日期与地区", () => {
  it("日期按精度写", () => {
    expect(formatReleaseDate("2021")).toBe("2021 年");
    expect(formatReleaseDate("2021-05")).toBe("2021 年 5 月");
    expect(formatReleaseDate("2021-05-04")).toBe("2021 年 5 月 4 日");
    expect(formatReleaseDate("May 2021")).toBe("May 2021");
  });

  it("地区代码写中文名；MusicBrainz 的全球、欧洲另写", () => {
    expect(regionName("XW")).toBe("全球");
    expect(regionName("xe")).toBe("欧洲");
    expect(regionName("JP")).toBe("日本");
  });
});

describe("版本名", () => {
  it("版本名优先用版本说明", () => {
    expect(versionLabelOf({ title: "White Light/White Heat (Deluxe Edition)", edition: "Deluxe Edition" })).toBe("Deluxe Edition");
    expect(versionLabelOf({ title: "Hounds of Love", edition: " " })).toBe("Hounds of Love");
  });
});

describe("发行信息里的原名", () => {
  const facts = { label: null, catalog_number: null, barcode: null, edition: "Live Piano Session II", source_type: null, media_type: null, album_types: ["Single"] };
  it("专辑显示名去掉了版本说明和类型后缀时，列出标签原名", () => {
    expect(releaseFacts({ ...facts, title: "给你的歌 (Live Piano Session II) - Single", album_title: "给你的歌" })[0]).toEqual({ label: "原名", value: "给你的歌 (Live Piano Session II) - Single", field: "title" });
  });
  it("显示名与原名相同时不列", () => {
    expect(releaseFacts({ ...facts, title: "13 Reasons Why (Season 3)", album_title: "13 Reasons Why (Season 3)" }).map((fact) => fact.label)).not.toContain("原名");
  });
});

describe("artistNameJoiners", () => {
  it("按顺序找到每位艺人时保留原文的连接词", () => {
    expect(artistNameJoiners("ryo feat. 初音ミク", ["ryo", "初音ミク"])).toEqual(["", " feat. ", ""]);
    expect(artistNameJoiners("A & B (Live)", ["A", "B"])).toEqual(["", " & ", " (Live)"]);
  });
  it("找不到或顺序不对时返回 null，由调用方用“ / ”连接", () => {
    expect(artistNameJoiners("A feat. B", ["A", "C"])).toBeNull();
    expect(artistNameJoiners("B feat. A", ["A", "B"])).toBeNull();
  });
});
