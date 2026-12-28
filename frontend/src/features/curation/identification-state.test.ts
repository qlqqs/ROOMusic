import { describe, expect, it } from "vitest";
import { formatUpcomingTime } from "../../shared/lib/time";
import { unmatchedResult } from "../../test/curation-data";
import { failedLookup, matchedMusicBrainz, matchResultsFixture } from "../../test/matches-data";
import type { IdentificationSourceDTO, ReleaseMatchResultDTO, UnresolvedDTO } from "./api/decoders";
import { unresolvedText } from "./curation-text";
import { type IdentificationState, identificationStateOf, sourcesVerdict, type SourcesVerdict } from "./identification-state";

const noClues = failedLookup({ state: "unidentified", reason: null, failed_at: null, retry_at: null });
const waiting = failedLookup({ state: "try_later" });
const matched = matchedMusicBrainz();
const unmatched = unmatchedResult("musicbrainz");
const conflict: ReleaseMatchResultDTO = { ...unmatched, status: "conflict" };
const dismissed: ReleaseMatchResultDTO = { ...unmatched, dismissal: { operation_id: "00000000-0000-4000-8000-000000000001", reason: "自制合集", created_at: "2026-01-05T09:00:00Z", by: { kind: "user", user: null, model: null } } };

function source(patch: Partial<IdentificationSourceDTO> = {}): IdentificationSourceDTO {
  return { id: "musicbrainz", name: "MusicBrainz", enabled: true, active: true, inactive_reason: null, unresolved: null, ...patch };
}

describe("一个来源的识别状态", () => {
  const off = source({ enabled: false, active: false, inactive_reason: "source_disabled" });

  it.each<[string, IdentificationSourceDTO, ReleaseMatchResultDTO | undefined, IdentificationState]>([
    ["停用前就匹配的仍算已匹配", off, matched, "matched"],
    ["重新查询出错不影响已有的匹配", source({ unresolved: failedLookup() }), matched, "matched"],
    ["停用的来源没有状态", off, undefined, "off"],
    ["停用的来源不写旧的“没认出”", off, unmatched, "off"],
    ["已确认不匹配", source(), dismissed, "dismissed"],
    ["分不出版本", source({ unresolved: failedLookup() }), conflict, "conflict"],
    ["没认出之后重新查询出错，写查询出错", source({ unresolved: failedLookup() }), unmatched, "query_error"],
    ["第一次查询就出错", source({ unresolved: failedLookup() }), undefined, "query_error"],
    ["在等重试", source({ unresolved: waiting }), undefined, "try_later"],
    ["线索不足没有去查", source({ unresolved: noClues }), undefined, "unidentified"],
    ["没认出", source(), unmatched, "unmatched"],
    ["还没轮到", source(), undefined, "pending"],
  ])("%s", (_case, item, result, expected) => {
    expect(identificationStateOf(item, result)).toBe(expected);
  });
});

describe("整张专辑的来源结论", () => {
  const plugin = (patch: Partial<IdentificationSourceDTO>) => source({ id: "plugin:synthetic", name: "合成唱片档案", ...patch });
  const pluginResult = (result: ReleaseMatchResultDTO) => ({ ...result, source: "plugin:synthetic" });

  it.each<[string, UnresolvedDTO | null, ReleaseMatchResultDTO[], IdentificationSourceDTO, SourcesVerdict]>([
    ["有一个来源认出就算认出", failedLookup(), [pluginResult(matched)], plugin({}), "matched"],
    ["能选版本排在出错前面", failedLookup(), [pluginResult(conflict)], plugin({}), "conflict"],
    ["有来源查询出错，不说都没认出", null, [unmatched], plugin({ unresolved: failedLookup({ source: "plugin:synthetic" }) }), "query_error"],
    ["有来源在等重试，不说都没认出", null, [unmatched], plugin({ unresolved: waiting }), "try_later"],
    ["有来源还没查，不说都没认出", null, [unmatched], plugin({}), "pending"],
    ["查完的都没认出", null, [unmatched, pluginResult(unmatched)], plugin({}), "unmatched"],
    ["停用的来源不计", null, [unmatched], plugin({ enabled: false, active: false }), "unmatched"],
    ["MusicBrainz 线索不足、插件没认出", noClues, [pluginResult(unmatched)], plugin({}), "unmatched"],
    ["只有线索不足", noClues, [], plugin({ enabled: false, active: false }), "unidentified"],
  ])("%s", (_case, unresolved, results, second, expected) => {
    const data = matchResultsFixture(results, true, unresolved);
    expect(sourcesVerdict({ ...data, sources: [source({ unresolved }), second] })).toBe(expected);
  });

  it("没有启用的来源时没有结论", () => {
    expect(sourcesVerdict({ ...matchResultsFixture([]), sources: [source({ enabled: false, active: false })] })).toBeNull();
  });
});

describe("为什么还没有结论", () => {
  const now = Date.parse("2026-01-05T08:00:00Z");
  const retryAt = "2026-01-06T02:20:00Z";
  const retry = `${formatUpcomingTime(retryAt, now)} 重试`;

  it.each<[string, Partial<UnresolvedDTO>, string]>([
    ["出错的就是这个来源，不重复写名字", {}, `返回的内容无效 · ${retry}`],
    ["出错的是别的来源，写出名字", { source: "acoustid", source_name: "AcoustID" }, `AcoustID 返回的内容无效 · ${retry}`],
    ["连不上", { reason: "source_unavailable" }, `无法连接 · ${retry}`],
    ["连不上别的来源", { reason: "source_unavailable", source: "acoustid", source_name: "AcoustID" }, `无法连接 AcoustID · ${retry}`],
    ["来源正常，只有这张的请求失败", { reason: "request_failed" }, `请求失败 · ${retry}`],
    ["在别的来源那里请求失败", { reason: "request_failed", source: "acoustid", source_name: "AcoustID" }, `AcoustID 请求失败 · ${retry}`],
    ["限流", { reason: "rate_limited" }, `限流 · ${retry}`],
    ["声纹没有来源名", { reason: "fingerprint_failed", source: "acoustid", source_name: "AcoustID", retry_at: null }, "无法计算声纹"],
    ["不认识的原因只写时间", { reason: "other" }, retry],
    ["重试时间已经过去，只写原因", { reason: "source_unavailable", retry_at: "2026-01-05T07:50:00Z" }, "无法连接"],
    ["线索不足没有原因和时间", { state: "unidentified", reason: null, failed_at: null, retry_at: null }, ""],
  ])("%s", (_case, patch, expected) => {
    expect(unresolvedText(source({ unresolved: failedLookup({ retry_at: retryAt, ...patch }) }), now)).toBe(expected);
  });
});
