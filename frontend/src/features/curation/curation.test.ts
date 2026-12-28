import { describe, expect, it } from "vitest";
import { sampleBody } from "../../test/api-samples";
import { decodeCurationProgress, decodeCurationSettings, decodeRedoPreview, decodeRedoRun, type CurationProgressDTO, type CurationSettingsDTO, type SuppressionDTO } from "./api/decoders";
import { correctionFieldText, correctionForMatchingOnly, correctionSourceText, isPairedIdentityMarker, matchConflictText, modelUnavailableText, needsAgentSettings, skippedReason, skippedSummary, sourceInactiveText, suppressionValueText } from "./curation-text";
import { progressRefetchInterval } from "./hooks/use-curation";
import { idleQueues } from "../../test/curation-data";

const settings = (patch: Partial<CurationSettingsDTO> = {}): CurationSettingsDTO => ({
  active: true, enabled: true, enabled_at: "2026-01-01T00:00:00Z", enabled_by: { id: "00000000-0000-4000-8000-000000000001", username: "curator" }, inactive_reason: null, paused: false, model: "", daily_token_limit: 10_000_000, max_request_tokens: 128_000, max_output_tokens: null, model_concurrency: 4, correction_enabled: true, correction_paused: false, judgement_enabled: true, judgement_paused: false, description_enabled: false, description_paused: false, ...patch,
});
const progress = (state: CurationProgressDTO["state"], total = 3): CurationProgressDTO => ({
  batch: null, correction: { waiting: 0, in_progress: 0, shelved: 0, rejection_rate: null, pause_reason: null, reason_detail: null, redo_waiting: 0 }, last_pass_finished_at: null, model: { concurrency: 4, running: 0, daily_token_limit: null, items: { in_progress: 0, shelved: 0, waiting_human: 0, waiting_model: 0 }, model: "", state: "disabled", today: { date: "2026-01-01", input_tokens: 0, output_tokens: 0, cached_input_tokens: 0, cache_write_tokens: 0 }, unavailable_reason: null, configured: true, pause_kind: null, reason_detail: null, retry_at: null, can_retry: false, context_hint: null, context_window: null, request_budget: 272000 }, pending: { waiting_model: 0 }, redo_run: null, queues: idleQueues(), releases: { total, processed: 0, matched: 0, unmatched: 0, conflict: 0, try_later: 0, query_error: 0, recheckable: 0 }, rule_version: 101, state,
});

describe("整理设置的接口解码", () => {
  it("读取不限和已配置的单次回复上限", () => {
    expect(decodeCurationSettings(sampleBody("curation/settings-disabled")).max_output_tokens).toBeNull();
    expect(decodeCurationSettings(sampleBody("curation/settings-model")).max_output_tokens).toBe(4096);
  });

  it("拒绝缺少或无效的单次回复上限", () => {
    const { max_output_tokens: _limit, ...withoutLimit } = settings();
    expect(() => decodeCurationSettings(withoutLimit)).toThrow(/\.max_output_tokens.*缺少字段/);
    for (const limit of [0, 1_000_000_000_001, 1.5, "4096"]) {
      expect(() => decodeCurationSettings({ ...withoutLimit, max_output_tokens: limit })).toThrow(/\.max_output_tokens/);
    }
  });
});

describe("进度的轮询", () => {
  it("工作或等扫描时 10 秒；设置与进度没对上时 10 秒直到对上；开着且空闲 60 秒；其余不轮询", () => {
    expect(progressRefetchInterval(progress("running"), settings())).toBe(10_000);
    expect(progressRefetchInterval(progress("waiting_for_scan"), undefined)).toBe(10_000);
    expect(progressRefetchInterval(progress("disabled"), settings())).toBe(10_000);
    expect(progressRefetchInterval(progress("paused"), settings())).toBe(10_000);
    expect(progressRefetchInterval(progress("idle"), settings({ paused: true }))).toBe(10_000);
    expect(progressRefetchInterval(progress("idle"), settings())).toBe(60_000);
    expect(progressRefetchInterval(progress("disabled"), settings({ enabled: false, active: false, inactive_reason: "disabled" }))).toBe(false);
    expect(progressRefetchInterval(progress("paused"), settings({ paused: true }))).toBe(false);
    expect(progressRefetchInterval(progress("unavailable"), settings())).toBe(false);
    expect(progressRefetchInterval(undefined, settings())).toBe(false);
  });

  it("只要全库重扫还在进行，即使整理空闲也每 10 秒读进度，停止后恢复 60 秒", () => {
    const { redo_run } = decodeCurationProgress(sampleBody("curation/progress-redo"));
    const { run: canceled } = decodeRedoRun(sampleBody("curation/redo-run-cancel"));
    expect(progressRefetchInterval({ ...progress("idle"), redo_run }, settings())).toBe(10_000);
    expect(progressRefetchInterval({ ...progress("idle"), redo_run: canceled }, settings())).toBe(60_000);
  });
});

describe("全库重做的接口解码", () => {
  it("预览区分空闲、已有重扫与模型不可用，进度保留待重新修正数和重扫阶段", () => {
    const preview = decodeRedoPreview(sampleBody("curation/redo-preview"));
    expect(preview).toMatchObject({ corrections: { scopes: 1 }, judgement: { all: 2, unsettled: 1 }, model: { available: true }, run: null });
    const { run } = decodeRedoPreview(sampleBody("curation/redo-preview-running"));
    expect(run).toMatchObject({ state: "running", stage: "reset" });
    expect(decodeCurationProgress(sampleBody("curation/progress-redo"))).toMatchObject({ correction: { redo_waiting: 1 }, redo_run: run });
    expect(decodeRedoPreview(sampleBody("curation/redo-preview-unavailable")).model).toEqual({ available: false, reason: "还没配置整理模型" });
  });

  it("拒绝缺少统计、负数及未知的重扫状态或阶段", () => {
    const { query, ...preview } = decodeRedoPreview(sampleBody("curation/redo-preview"));
    const { run } = decodeRedoRun(sampleBody("curation/redo-run-start"));
    expect(() => decodeRedoPreview(preview)).toThrow(/\.query.*缺少字段/);
    expect(() => decodeRedoPreview({ ...preview, query: { ...query, all: -1 } })).toThrow(/\.query\.all/);
    expect(() => decodeRedoRun({ run: { ...run, state: "waiting" } })).toThrow(/\.run\.state/);
    expect(() => decodeRedoRun({ run: { ...run, stage: "skipped" } })).toThrow(/\.run\.stage/);
  });
});

describe("文案", () => {
  it.each([
    ["flattened_discs", "多张碟片在同一文件夹"],
    ["duration_soft", "时长略有出入"],
    ["duration_outlier", "有一首时长相差较大"],
    ["request_limit", "查询次数已用完"],
    ["title_artist_mismatch", "标题和艺人均不一致"],
    ["inferred_positions", "曲号由推断得出"],
    ["mixed_release_tags", "标签里有几个发行编号"],
    ["video_media_absent", "外部多出视频碟"],
  ] as const)("识别差异码 %s 写成短语", (code, text) => {
    expect(matchConflictText(code)).toBe(text);
  });

  it("未知的识别差异码写成“其他差异”", () => {
    expect(matchConflictText("brand_new_code")).toBe("其他差异");
  });

  it.each([
    ["configuration", "模型接口拒绝了请求。修正配置或测试连接成功后继续。", true],
    ["provider_quota", "服务商额度或余额不足，将定时自动重试。", false],
    ["empty_replies", "模型未按要求的格式提交结果，测试连接成功后继续。", true],
    ["tool_unsupported_override", "你在 Agent 设置中将此模型标记为不支持工具调用。请更换模型或修改此设置。", true],
    ["other", "整理模型当前不可用。", false],
  ] as const)("模型不可用原因 %s 对应文案与 Agent 设置入口", (reason, message, needsSettings) => {
    expect(modelUnavailableText(reason, true)).toBe(message);
    expect(needsAgentSettings(reason)).toBe(needsSettings);
  });

  it("非开启者看到开启者标记模型不支持工具调用", () => {
    expect(modelUnavailableText("tool_unsupported_override", false)).toBe("启用者在 Agent 设置中将模型标记为不支持工具调用。");
  });

  it("外部源停用的原因不认识时写通用说明，没有原因时不写", () => {
    expect(sourceInactiveText("other")).toBe("暂时无法使用。");
    expect(sourceInactiveText(null)).toBeNull();
  });

  it("插件被停用的原因写成怎么处理", () => {
    expect(sourceInactiveText("hash_changed")).toBe("插件文件已被修改，已停用。请重新上传并确认后再使用。");
    expect(sourceInactiveText("invalid_manifest")).toBe("清单无效，已停用。请重新上传。");
  });

  const placement = (path: string, album: string, disc: number) => ({ path, file: path, album, disc, track: 1, size: 1, modified: 1, root_id: "00000000-0000-4000-8000-000000000001" });
  it.each<[subject: string, value: SuppressionDTO["value"], text: string]>([
    ["label", { mode: "set", value: "Sample Label" }, "Sample Label"],
    ["year", { mode: "null" }, "留空"],
    ["album_types", { mode: "set", value: ["Album", "Live"] }, "Album + Live"],
    ["artwork", { source: "coverartarchive", external_id: "42" }, "Cover Art Archive · 42"],
    ["group_join", { group_id: "g" }, "归入另一张专辑"],
    ["artist_merge", { artist_id: "a", name: "Sample Artist" }, "与“Sample Artist”合并"],
    ["release_merge", { release_id: "r", title: "Quartet Disc Two" }, "与《Quartet Disc Two》合并"],
    ["correction_alias", "Sample Alias", "Sample Alias"],
    ["credit_parts_composer", [["甲", "乙"], [" & ", ""]], "甲、乙"],
    ["split_credit", { role: "track_artist", local_text: "甲 & 乙", credits: [{ ArtistID: "1", Name: "甲", JoinPhrase: " & " }, { ArtistID: "2", Name: "乙", JoinPhrase: "" }] }, "“甲 & 乙”拆分为 甲、乙"],
    ["local_model_grouping", [placement("甲/专辑/CD1/01.flac", "1", 1), placement("甲/专辑/CD2/01.flac", "1", 2)], "甲/专辑 · 按模型判断将 2 个文件归为一张专辑（2 碟）"],
    ["local_model_grouping", [placement("01.flac", "1", 1), placement("02.flac", "2", 1)], "按模型判断将 2 个文件分为 2 张专辑"],
    ["something_new", { unknown: 1 }, "—"],
  ])("标记的值：%s %j 写成“%s”", (subject, value, text) => {
    expect(suppressionValueText({ subject, value })).toBe(text);
  });

  it("封面与歌词按外部编号的那一半不单独列出", () => {
    expect(isPairedIdentityMarker({ subject: "lyrics_source" })).toBe(true);
    expect(isPairedIdentityMarker({ subject: "lyrics" })).toBe(false);
  });

  it("跳过的原因归类计数，未知的码有兜底，临时性失败提示可以再试", () => {
    expect(skippedReason("something_new")).toBe("无法撤销");
    expect(skippedReason("database_unavailable")).toBe("暂时无法撤销，请重试");
    expect(skippedSummary([{ code: "revert_conflict" }, { code: "revert_conflict" }, { code: "already_reverted" }])).toEqual(["之后已被修改 2 条", "已撤销 1 条"]);
  });
});

describe("模型修正的角色署名拆分", () => {
  it("旧共同专辑名显示为历史字段", () => {
    expect(correctionFieldText({ field: "group", track_id: null })).toBe("共同专辑名（已停用）");
    expect(correctionForMatchingOnly("group")).toBe(false);
  });

  it("字段名按角色写，出处写出同一标签的第几项", () => {
    expect(correctionFieldText({ field: "composer", track_id: "t" })).toBe("作曲署名拆分");
    expect(correctionFieldText({ field: "lyricist", track_id: "t" })).toBe("作词署名拆分");
    expect(correctionSourceText({ file_id: "f", path: "a/01.flac", tag: "COMPOSER", occurrence_index: 1, quote: "甲 & 乙" })).toContain("标签 COMPOSER 第 2 项");
    expect(correctionSourceText({ file_id: "f", path: "a/01.flac", tag: "COMPOSER", quote: "甲 & 乙" })).not.toContain("第");
  });
});
