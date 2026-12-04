import { describe, expect, it } from "vitest";
import { decode as d } from "../../../shared/api";
import { seedArtistCandidates, artistDataOf } from "../../../test/artist-data";
import { catalogDataOf } from "../../../test/catalog-data";
import { claimDetail } from "../../../test/claim-data";
import { curationDataOf } from "../../../test/curation-data";
import { governanceDataOf, seedClaim, seedIssues } from "../../../test/governance-data";
import { respondToInbox } from "../../../test/inbox-data";
import { seedInboxSources, seedMatches } from "../../../test/matches-data";
import { withValue, without } from "../../../test/mutate";
import { decodeInboxPage } from "./decoders";

function response(params = "") {
  const catalog = catalogDataOf();
  const governance = governanceDataOf(catalog);
  const curation = curationDataOf(governance);
  const artists = artistDataOf();
  seedArtistCandidates(artists);
  seedClaim(governance, claimDetail(1));
  const { first } = seedMatches(curation, catalog);
  seedInboxSources(curation, first.release_id);
  seedIssues(governance, first.release_id, { grouping: { sourceRefs: ["synthetic/01.flac"] } });
  return respondToInbox(governance, curation, artists, new URLSearchParams(params)).body;
}

describe("decodeInboxPage", () => {
  it("汇总按对象计数，切换视图、类别、分页后保留汇总", () => {
    const full = decodeInboxPage(response());
    expect(new Set(full.items.map((item) => item.kind))).toEqual(new Set(["claim", "release", "artist"]));
    expect(full.summary.open.all).toBe(full.items.length);
    expect(full.summary.open).toMatchObject({ source: 2, grouping: 1, claim: 1 });
    expect(full.summary.done).toEqual({ all: 3, reviewed: 0, ignored: 0, relaxed: 2, corrected: 1 });
    const filtered = decodeInboxPage(response("view=done&category=relaxed&page=2&page_size=1"));
    expect(filtered.summary).toEqual(full.summary);
    expect(filtered.pagination).toEqual({ page: 2, page_size: 1, total: 2 });
    expect(filtered.items[0]?.done).toMatchObject([{ category: "relaxed", by: { kind: "program" } }]);
  });

  it.each([
    ["缺少全库汇总", (body: unknown) => without(body, ["summary"])],
    ["未知对象类别", (body: unknown) => withValue(body, ["items", 0, "kind"], "track")],
    ["未知处理者", (body: unknown) => withValue(body, ["items", 0, "done", 0, "by", "kind"], "plugin")],
    ["负数对象计数", (body: unknown) => withValue(body, ["summary", "open", "all"], -1)],
    ["超过最大分页", (body: unknown) => withValue(body, ["pagination", "page_size"], 101)],
  ])("拒绝%s", (_label, alter) => {
    expect(() => decodeInboxPage(alter(response("view=done")))).toThrow(d.DecodeError);
  });
});
