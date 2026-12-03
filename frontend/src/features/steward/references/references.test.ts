import { describe, expect, it } from "vitest";
import { referenceOf, referenceRequestOf } from "./references";

const id = "00000000-0000-4000-8000-0000000000A1";

describe("站内引用", () => {
  it("认出五类站内对象与 MusicBrainz 发行，ID 统一小写；别的地址不是引用", () => {
    expect(referenceOf(`roomusic:album/${id}`)).toEqual({ kind: "album", id: id.toLowerCase() });
    expect(referenceOf(`roomusic:playlist/${id}`)).toEqual({ kind: "playlist", id: id.toLowerCase() });
    expect(referenceOf(`https://musicbrainz.org/release/${id}/`)).toEqual({ kind: "external", id: id.toLowerCase() });
    expect(referenceOf(`roomusic:label/${id}`)).toBeNull();
    expect(referenceOf("roomusic:album/not-an-id")).toBeNull();
    expect(referenceOf(`https://musicbrainz.org/artist/${id}`)).toBeNull();
    expect(referenceOf("javascript:alert(1)")).toBeNull();
    expect(referenceOf(undefined)).toBeNull();
  });

  it("从各段文字收集请求：按类去重排序，没有引用时是 null", () => {
    const other = "00000000-0000-4000-8000-0000000000b2";
    expect(referenceRequestOf(["没有引用", "[链接](https://example.org)"])).toBeNull();
    expect(referenceRequestOf([`[甲](roomusic:track/${other}) [乙](roomusic:track/${id})`, `[甲](roomusic:track/${other}) [丙](https://musicbrainz.org/release/${id})`])).toEqual({
      tracks: [id.toLowerCase(), other],
      external_releases: [id.toLowerCase()],
    });
  });
});
