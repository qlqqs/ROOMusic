import { describe, expect, it } from "vitest";
import { legacyCurationTarget } from "./legacy-curation";

describe("旧自动整理地址", () => {
  it.each([
    [{}, { to: "/settings/library", search: { tab: "curation" } }],
    [{ batch_page: "2" }, { to: "/settings/library", search: { tab: "records", log: "batches", batch_page: 2 } }],
    [{ marker_page: 3 }, { to: "/settings/library", search: { tab: "records", log: "markers", marker_page: 3 } }],
    [{ conflict_page: 4 }, { to: "/inbox", search: { category: "source" } }],
    [{ relaxed_page: 5, relaxed_scope: "version_uncertain" }, { to: "/inbox", search: { view: "done", category: "relaxed" } }],
    [{ relaxed_scope: "version_uncertain" }, { to: "/inbox", search: { view: "done", category: "relaxed" } }],
    [{ relaxed_page: 6, relaxed_scope: "all" }, { to: "/inbox", search: { view: "done", category: "relaxed" } }],
    [{ correction_page: 7 }, { to: "/inbox", search: { view: "done", category: "corrected" } }],
    [{ batch_page: "0", marker_page: 2.5, conflict_page: 1, relaxed_scope: "unknown", correction_page: "2" }, { to: "/inbox", search: { view: "done", category: "corrected" } }],
  ])("把 %j 映射到对应页面", (search, expected) => {
    expect(legacyCurationTarget(search)).toEqual(expected);
  });
});
