import { describe, expect, it } from "vitest";
import type { FieldProvenanceDTO } from "./api/decoders";
import { differenceKinds, digestProvenance } from "./provenance-digest";

const musicbrainz = (value: FieldProvenanceDTO["value"]) => ({ layer: "external" as const, source: "musicbrainz", value, valid: true });

function compared(field: string, local: FieldProvenanceDTO["value"], external: FieldProvenanceDTO["value"], track_id?: string): FieldProvenanceDTO {
  return { field, ...(track_id === undefined ? {} : { track_id }), layer: "scan", value: local, overridden: [musicbrainz(external)] };
}

describe("归纳取值来历", () => {
  it("按实际显示文本比较，亚秒差异与相同的艺人只计入一致项", () => {
    const digest = digestProvenance([
      compared("album_artist", "Local Orchestra", "External Orchestra"),
      compared("duration_ms", 180_050, 180_350, "track-1"),
      compared("artist", "Local Orchestra", "Local Orchestra", "track-1"),
    ]);
    expect(digest.rows).toEqual([expect.objectContaining({
      field: "album_artist", target: "release",
      local: { text: "Local Orchestra", layer: "scan", source: undefined, shown: true },
      external: { text: "External Orchestra", layer: "external", source: "musicbrainz", shown: false },
    })]);
    expect(digest.consistent).toBe(2);
  });

  it.each(["invalid_value", "placeholder"])("本地值被拒用时保留原因 %s 与显示中的外部值", (reason) => {
    const digest = digestProvenance([{
      ...musicbrainz("Album"), field: "album_types",
      overridden: [{ layer: "scan", value: "?", valid: false, reason }],
    }]);
    expect(digest.rows).toEqual([expect.objectContaining({ rejected: reason, local: null, external: expect.objectContaining({ shown: true, text: "Album" }) })]);
    expect(digest.filled).toEqual([]);
  });

  it("一致项逐个列出专辑字段，曲目按字段合并并且只计入一致的曲目", () => {
    const { consistent, consistentItems } = digestProvenance([
      compared("title", "Album", "Album"),
      compared("album_artist", "Quartet", "Quartet"),
      compared("title", "Prelude", "Prelude", "track-1"),
      compared("title", "Fugue", "Fugue", "track-2"),
      compared("title", "Finale", "Finale (Live)", "track-3"),
      compared("artist", "Quartet", "Quartet", "track-3"),
    ]);

    expect(consistent).toBe(5);
    expect(consistentItems).toEqual([
      expect.objectContaining({ field: "title", target: "release", count: 1 }),
      expect.objectContaining({ field: "album_artist", target: "release", count: 1 }),
      expect.objectContaining({ field: "title", target: "track", count: 2 }),
      expect.objectContaining({ field: "artist", target: "track", count: 1 }),
    ]);
  });

  it.each(["manual", "model"] as const)("%s 改过的字段即使没有外部值也列出", (layer) => {
    const digest = digestProvenance([{
      field: "title", layer, value: "Edited Title",
      overridden: [{ layer: "scan", value: "File Title", valid: true }],
    }]);
    expect(digest.rows).toEqual([expect.objectContaining({ local: expect.objectContaining({ text: "Edited Title", shown: true, layer }), external: null })]);
  });

  it("补上的专辑字段各自显示，曲目按字段与来源分别计数", () => {
    const filled = { ...musicbrainz("XX0000000001"), field: "isrc", overridden: [] };
    const digest = digestProvenance([
      { ...musicbrainz("Sample Records"), field: "label", overridden: [] },
      { ...musicbrainz("GB"), field: "country", overridden: [] },
      { ...filled, track_id: "track-1" },
      { ...filled, track_id: "track-2", value: "XX0000000002" },
      { ...filled, track_id: "track-3", source: "acoustid" },
      { ...filled, track_id: "track-3", field: "recording_title", value: "Recording" },
    ]);
    expect(digest.rows).toEqual([]);
    expect(digest.consistent).toBe(0);
    expect(digest.filled).toEqual([
      expect.objectContaining({ field: "label", target: "release", count: 1, text: "Sample Records" }),
      expect.objectContaining({ field: "country", target: "release", count: 1 }),
      expect.objectContaining({ field: "isrc", target: "track", source: "musicbrainz", count: 2 }),
      expect.objectContaining({ field: "isrc", target: "track", source: "acoustid", count: 1 }),
      expect.objectContaining({ field: "recording_title", target: "track", source: "musicbrainz", count: 1 }),
    ]);
  });

  it("同一曲目字段的相同差异只列一行，保留曲目数及目标", () => {
    const { rows } = digestProvenance([
      compared("artist", "Leaether", "Leæther", "track-1"),
      compared("artist", "Leaether", "Leæther", "track-2"),
    ]);
    expect(rows).toEqual([expect.objectContaining({ field: "artist", count: 2, extra: 0, differences: [], trackIds: ["track-1", "track-2"] })]);
  });

  it("每首写法不同时，选字母差异明显的例子并列出其余首数与全部差异类别", () => {
    const { rows } = digestProvenance([
      compared("title", "Don't go", "Don’t go", "track-1"),
      compared("title", "Drive", "DRIVE", "track-2"),
      compared("title", "Reedit", "Remix", "track-3"),
      compared("title", "This  Way", "This Way", "track-4"),
    ]);
    expect(rows).toEqual([expect.objectContaining({
      count: 4, extra: 3, differences: ["quotes", "case", "spelling", "space"],
      local: expect.objectContaining({ text: "Reedit" }), external: expect.objectContaining({ text: "Remix" }),
    })]);
  });
});

describe("曲名差异类别", () => {
  it.each([
    ["Night", "night", ["case"]],
    ["“Don’t”", "\"Don't\"", ["quotes"]],
    ["Two  words", "Two words", ["space"]],
    ["Leaether", "Leæther", ["spelling"]],
    ["DON'T  GO", "don’t go", ["quotes", "space", "case"]],
    ["Same", "Same", []],
  ])("%s 对 %s", (local, external, kinds) => {
    expect(differenceKinds(local, external)).toEqual(kinds);
  });
});
