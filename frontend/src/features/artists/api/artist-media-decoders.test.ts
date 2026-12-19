import { expect, it } from "vitest";
import { sampleBody } from "../../../test/api-samples";
import { without, withValue } from "../../../test/mutate";
import { decodeArtistBioByLang, decodeArtistDetail, decodeArtistLinkPreview, decodeArtistMediaReject, decodeArtistMediaWrite, decodeArtistWebSearch } from "./decoders";
import { artistWebSearchOf } from "../../../test/artist-web-search-data";
import { artistBio } from "../../../test/artist-media-data";

const manualDetail = decodeArtistDetail(sampleBody("artists/detail-manual-media"));

it("按语言读取简介时，接受 null 和中英文正文", () => {
  expect(decodeArtistBioByLang({ bio: null })).toStrictEqual({ bio: null });
  for (const lang of ["zh", "en"]) {
    const response = { bio: { ...artistBio, lang } };
    expect(decodeArtistBioByLang(response)).toStrictEqual(response);
  }
});

it("按语言读取简介时，拒绝缺失的正文键或语言，以及 zh、en 之外的语言", () => {
  expect(() => decodeArtistBioByLang({})).toThrow(/bio/);
  expect(() => decodeArtistBioByLang(without({ bio: artistBio }, ["bio", "lang"]))).toThrow(/bio\.lang/);
  for (const lang of ["zh-CN", "ja", null]) {
    expect(() => decodeArtistBioByLang({ bio: { ...artistBio, lang } })).toThrow(/bio\.lang/);
  }
});

it("读取人工图片与简介、可空来源地址和当前外部对应", () => {
  expect(manualDetail.image).toMatchObject({ source: "manual", source_url: null });
  expect(manualDetail.bio).toMatchObject({ source: "manual", source_url: null });
  expect(manualDetail.links).toEqual({
    musicbrainz: "00000000-0000-4000-8000-000000000002",
    wikidata: "Q900001",
    judged_by_model: false,
    operation_id: "00000000-0000-4000-8000-000000000003",
  });
  const links = { musicbrainz: null, wikidata: null, judged_by_model: false, operation_id: null };
  expect(decodeArtistDetail({ ...manualDetail, links }).links).toEqual(links);
});

it("保留图片和简介的插件来源", () => {
  const source = "plugin:artist-media-01";
  const detail = decodeArtistDetail({
    ...manualDetail,
    image: { ...manualDetail.image, source },
    bio: { ...manualDetail.bio, source },
  });
  expect(detail.image?.source).toBe(source);
  expect(detail.bio?.source).toBe(source);
});

it.each(["plugin:", "plugin:ab", "plugin:ABC", "plugin:artist_media", `plugin:${"a".repeat(41)}`])(
  "拒绝非法的插件来源 %s",
  (source) => {
    expect(() => decodeArtistDetail({ ...manualDetail, image: { ...manualDetail.image, source } })).toThrow(/image\.source/);
    expect(() => decodeArtistDetail({ ...manualDetail, bio: { ...manualDetail.bio, source } })).toThrow(/bio\.source/);
  },
);

it("拒绝不合法的对应条目号", () => {
  expect(() => decodeArtistDetail({ ...manualDetail, links: { ...manualDetail.links, musicbrainz: "Q1" } })).toThrow(/links\.musicbrainz/);
  expect(() => decodeArtistDetail({ ...manualDetail, links: { ...manualDetail.links, wikidata: "Q0" } })).toThrow(/links\.wikidata/);
});

it.each(["set-image", "set-bio", "set-links"])("解码写入结果 %s，拒绝非法版本号", (name) => {
  const sample = sampleBody(`artists/${name}`);
  const result = decodeArtistMediaWrite(sample);
  expect(result).toEqual(sample);
  expect(() => decodeArtistMediaWrite({ ...result, revision: 0 })).toThrow(/revision/);
});

it("解码标记结果中的人工层与自动层，拒绝未知层", () => {
  const sample = sampleBody("artists/reject-media");
  const result = decodeArtistMediaReject(sample);
  expect(result).toEqual(sample);
  expect(result.layer).toBe("manual");
  expect(decodeArtistMediaReject({ ...result, layer: "auto" }).layer).toBe("auto");
  expect(() => decodeArtistMediaReject({ ...result, layer: "plugin" })).toThrow(/layer/);
});

it("解码预览及可空字段，拒绝未知来源和非布尔的名字匹配结果", () => {
  const sample = sampleBody("artists/link-preview");
  const preview = decodeArtistLinkPreview(sample);
  expect(preview).toEqual(sample);
  const wikidata = { ...preview, source: "wikidata", external_id: "Q42", wikidata: "Q42", musicbrainz: null, description: null };
  expect(decodeArtistLinkPreview(wikidata)).toEqual(wikidata);
  expect(() => decodeArtistLinkPreview({ ...preview, source: "manual" })).toThrow(/source/);
  expect(() => decodeArtistLinkPreview({ ...preview, name_matches: "false" })).toThrow(/name_matches/);
});

it("保留网络搜索的简介与图片来源、可空来源地址及引用", () => {
  const sample = sampleBody("artists/detail-web-search");
  const detail = decodeArtistDetail(sample);
  expect(detail).toStrictEqual(sample);
  const citations = [{ title: "演出名录", url: "https://artists.example.org/profile" }];
  expect(detail.bio).toMatchObject({ source: "web_search", citations });

  const image = { ...manualDetail.image, source: "web_search", citations };
  expect(decodeArtistDetail({ ...detail, image }).image).toStrictEqual(image);
  expect(() => decodeArtistDetail(without(sample, ["bio", "citations"]))).toThrow(/bio\.citations/);
  expect(() => decodeArtistDetail(withValue(sample, ["bio", "citations", 0, "title"], null))).toThrow(/bio\.citations.*title/);
  expect(() => decodeArtistDetail({ ...detail, image: { ...image, citations: Array(6).fill(citations[0]) } })).toThrow(/image\.citations/);
});

it("解码网络搜索的五种状态和待确认候选，拒绝未知状态及不合规候选", () => {
  const sample = sampleBody("artists/web-search");
  expect(decodeArtistWebSearch(sample)).toStrictEqual(sample);
  for (const state of ["none", "queued", "running", "shelved"] as const) {
    const input = artistWebSearchOf({ state });
    expect(decodeArtistWebSearch(input)).toStrictEqual(input);
  }
  expect(() => decodeArtistWebSearch(without(sample, ["candidates"]))).toThrow(/candidates/);
  expect(() => decodeArtistWebSearch(withValue(sample, ["state"], "completed"))).toThrow(/state/);
  expect(() => decodeArtistWebSearch(withValue(sample, ["candidates", 0, "exception_id"], "Q900001"))).toThrow(/candidates.*exception_id/);
  expect(() => decodeArtistWebSearch(withValue(sample, ["candidates", 0, "source"], "web_search"))).toThrow(/candidates.*source/);
});
