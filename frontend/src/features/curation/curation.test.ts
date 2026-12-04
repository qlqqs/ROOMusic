import { describe, expect, it } from "vitest";
import { sampleBody } from "../../test/api-samples";
import { decodeCurationProgress, decodeRedoPreview, decodeRedoRun, type CurationProgressDTO, type CurationSettingsDTO, type SuppressionDTO } from "./api/decoders";
import { conflictReasonText, correctionFieldText, correctionForMatchingOnly, correctionSourceText, isPairedIdentityMarker, matchConflictText, modelUnavailableText, needsAgentSettings, queueText, skippedReason, skippedSummary, suppressionSubjectText, suppressionValueText } from "./curation-text";
import { dismissHint, hintDismissed, shouldShowFirstScanHint } from "./first-scan-hint";
import { progressRefetchInterval } from "./hooks/use-curation";
import { idleQueues } from "../../test/curation-data";

const settings = (patch: Partial<CurationSettingsDTO> = {}): CurationSettingsDTO => ({
  active: true, enabled: true, enabled_at: "2026-01-01T00:00:00Z", enabled_by: { id: "00000000-0000-4000-8000-000000000001", username: "curator" }, inactive_reason: null, paused: false, model: "", daily_token_limit: 10_000_000, max_request_tokens: 128_000, model_concurrency: 4, ...patch,
});
const progress = (state: CurationProgressDTO["state"], total = 3): CurationProgressDTO => ({
  batch: null, correction: { corrected_releases: 0, written_fields: 0, waiting: 0, in_progress: 0, shelved: 0, rejection_rate: null, pause_reason: null, reason_detail: null, redo_waiting: 0 }, last_pass_finished_at: null, model: { concurrency: 4, running: 0, daily_token_limit: null, items: { in_progress: 0, shelved: 0, waiting_human: 0, waiting_model: 0 }, model: "", state: "disabled", today: { date: "2026-01-01", input_tokens: 0, output_tokens: 0, cached_input_tokens: 0, cache_write_tokens: 0 }, unavailable_reason: null, configured: true, pause_kind: null, reason_detail: null, retry_at: null, can_retry: false, context_hint: null }, pending: { waiting_model: 0 }, redo_run: null, queues: idleQueues(), releases: { total, processed: 0, matched: 0, unmatched: 0, conflict: 0, try_later: 0, query_error: 0 }, rule_version: 101, state,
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

describe("一次性提示", () => {
  const never = settings({ enabled: false, active: false, enabled_at: null, enabled_by: null, inactive_reason: "disabled" });
  it("只对管理员、曲库里有发行、从未打开过、没有关掉过时出现", () => {
    expect(shouldShowFirstScanHint({ isAdmin: true, settings: never, progress: progress("disabled"), dismissed: false })).toBe(true);
    expect(shouldShowFirstScanHint({ isAdmin: false, settings: never, progress: progress("disabled"), dismissed: false })).toBe(false);
    expect(shouldShowFirstScanHint({ isAdmin: true, settings: never, progress: progress("disabled", 0), dismissed: false })).toBe(false);
    expect(shouldShowFirstScanHint({ isAdmin: true, settings: never, progress: progress("disabled"), dismissed: true })).toBe(false);
    // 打开过又关掉：enabled_at 保留，不再提示。
    expect(shouldShowFirstScanHint({ isAdmin: true, settings: settings({ enabled: false, active: false, inactive_reason: "disabled" }), progress: progress("disabled"), dismissed: false })).toBe(false);
  });

  it("本地存储不可用时当作没有关掉过，关掉也不报错", () => {
    const original = Object.getOwnPropertyDescriptor(window, "localStorage");
    Object.defineProperty(window, "localStorage", { configurable: true, get: () => { throw new Error("blocked"); } });
    try {
      expect(hintDismissed("u")).toBe(false);
      expect(() => dismissHint("u")).not.toThrow();
    } finally {
      if (original !== undefined) Object.defineProperty(window, "localStorage", original);
    }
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

  it("未知的识别差异码写成“其他差异”，冲突原因按短语去重", () => {
    expect(matchConflictText("brand_new_code")).toBe("其他差异");
    expect(conflictReasonText("", ["request_limit", "duration_soft", "request_limit"])).toBe("冲突：查询次数已用完、时长略有出入");
  });

  it("识别队列写出专辑专属错误和重试时刻，声纹错误省略内部来源名", () => {
    const { queues } = decodeCurationProgress(sampleBody("curation/progress-album-retry"));
    const queue = queues.find(({ id }) => id === "release");
    if (queue === undefined || queue.retry_at === null) throw new Error("缺少识别队列重试样本");
    const retryAt = queue.retry_at;
    const formatTime = (iso: string) => {
      expect(iso).toBe(retryAt);
      return "10:30";
    };

    expect(queueText(queue, formatTime)).toBe("MusicBrainz 返回的数据无效，约 10:30 重试此专辑 · 剩余 1");
    expect(queueText({ ...queue, pause_reason: "invalid_query" }, formatTime)).toBe("MusicBrainz 查询条件无效，约 10:30 重试此专辑 · 剩余 1");
    expect(queueText({ ...queue, pause_reason: "fingerprint_failed", source: "local_fingerprint" }, formatTime)).toBe("无法计算声纹，约 10:30 重试此专辑 · 剩余 1");
  });

  it.each([
    ["configuration", "模型接口拒绝了请求。修正配置或测试连接成功后继续。", true],
    ["provider_quota", "服务商额度或余额不足，将定时自动重试。", false],
    ["empty_replies", "模型未按要求的格式提交结果，测试连接成功后继续。", true],
    ["tool_unsupported_override", "你在 Agent 设置中将此模型标记为不支持工具调用。请更换模型或修改此设置。", true],
  ] as const)("模型不可用原因 %s 对应文案与 Agent 设置入口", (reason, message, needsSettings) => {
    expect(modelUnavailableText(reason, true)).toBe(message);
    expect(needsAgentSettings(reason)).toBe(needsSettings);
  });

  it("非开启者看到开启者标记模型不支持工具调用", () => {
    expect(modelUnavailableText("tool_unsupported_override", false)).toBe("启用者在 Agent 设置中将模型标记为不支持工具调用。");
  });

  const marker = (subject: string, value: SuppressionDTO["value"]): SuppressionDTO => ({
    created_at: "2026-01-01T00:00:00Z", created_by: "00000000-0000-4000-8000-000000000001", id: "00000000-0000-4000-8000-000000000002", operation_id: null,
    subject, target_id: "00000000-0000-4000-8000-000000000003", target_type: "release", value, value_hash: "x",
  });
  it("标记的类别与值：字段写值或留空，封面写来源与编号，归组不显示 ID", () => {
    expect([suppressionSubjectText(marker("label", {})), suppressionValueText(marker("label", { mode: "set", value: "Sample Label" }))]).toEqual(["厂牌", "Sample Label"]);
    expect(suppressionValueText(marker("year", { mode: "null" }))).toBe("留空");
    expect(suppressionValueText(marker("artwork", { source: "coverartarchive", external_id: "42" }))).toBe("Cover Art Archive · 42");
    expect([suppressionSubjectText(marker("group_join", {})), suppressionValueText(marker("group_join", { group_id: "g" }))]).toEqual(["归组", "归入另一张专辑"]);
    expect([suppressionSubjectText(marker("release_merge", {})), suppressionValueText(marker("release_merge", { release_id: "r", title: "Quartet Disc Two" }))]).toEqual(["自动合并发行", "与《Quartet Disc Two》合并"]);
    expect(isPairedIdentityMarker(marker("lyrics_source", {}))).toBe(true);
    expect(isPairedIdentityMarker(marker("lyrics", {}))).toBe(false);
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
