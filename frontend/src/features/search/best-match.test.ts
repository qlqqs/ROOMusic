import { describe, expect, it } from "vitest";
import { searchAlbumItem, searchArtistPage, searchTrackItem } from "../../test/search-data";
import { bestMatchOf } from "./best-match";

const sample = searchArtistPage().items[0];
if (sample === undefined) throw new Error("缺少艺人搜索样本");
const artist = { ...sample, match: { ...sample.match, kind: "exact" as const, field: "artist_name" as const } };
const albumSample = searchAlbumItem();
const album = { ...albumSample, match: { ...albumSample.match, kind: "exact" as const, field: "release_title" as const } };
const trackSample = searchTrackItem();
const track = { ...trackSample, match: { ...trackSample.match, kind: "exact" as const, field: "track_title" as const } };

describe("最佳匹配", () => {
  it.each(["artist_name", "artist_alias"] as const)("艺人 %s 完全匹配优先于专辑与曲目", (field) => {
    const item = { ...artist, match: { ...artist.match, field } };
    expect(bestMatchOf([item], [album], [track])).toEqual({ kind: "artist", item });
  });

  it("艺人仅开头相同，则专辑名完全匹配优先于曲目", () => {
    const prefix = { ...artist, match: { ...artist.match, kind: "prefix" as const } };
    expect(bestMatchOf([prefix], [album], [track])).toEqual({ kind: "album", item: album });
  });

  it("专辑的厂牌完全匹配不算名字，继续检查曲目名", () => {
    const label = { ...album, match: { ...album.match, field: "label" as const } };
    expect(bestMatchOf(undefined, [label], [track])).toEqual({ kind: "track", item: track });
  });

  it("各类只检查第一条，开头相同或非名字字段不算", () => {
    const prefix = { ...album, match: { ...album.match, kind: "prefix" as const } };
    const credit = { ...track, match: { ...track.match, field: "credit" as const } };
    expect(bestMatchOf([], [prefix, album], [credit, track])).toBeNull();
  });

  it("没有任何结果时返回 null", () => {
    expect(bestMatchOf([], undefined, [])).toBeNull();
  });
});
