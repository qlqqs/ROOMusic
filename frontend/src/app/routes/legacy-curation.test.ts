import { describe, expect, it } from "vitest";
import { legacyCurationTarget } from "./legacy-curation";

describe("旧自动整理地址", () => {
  it.each([
    [{}, { to: "/settings/library", search: { tab: "curation" } }],
    [{ batch_page: "2" }, { to: "/settings/library", search: { tab: "records", log: "batches", batch_page: 2 } }],
    [{ marker_page: 3 }, { to: "/settings/library", search: { tab: "records", log: "markers", marker_page: 3 } }],
    [{ conflict_page: 4 }, { to: "/matches", search: { page: 4 } }],
    [{ relaxed_page: 5, relaxed_scope: "version_uncertain" }, { to: "/matches", search: { tab: "relaxed", page: 5, scope: "version_uncertain" } }],
    [{ relaxed_scope: "version_uncertain" }, { to: "/matches", search: { tab: "relaxed", scope: "version_uncertain" } }],
    [{ relaxed_page: 6, relaxed_scope: "all" }, { to: "/matches", search: { tab: "relaxed", page: 6 } }],
    [{ correction_page: 7 }, { to: "/matches", search: { tab: "corrections", page: 7 } }],
    [{ batch_page: "0", marker_page: 2.5, conflict_page: 1, relaxed_scope: "unknown", correction_page: "2" }, { to: "/matches", search: { tab: "corrections", page: 2 } }],
  ])("把 %j 映射到对应页面", (search, expected) => {
    expect(legacyCurationTarget(search)).toEqual(expected);
  });
});
