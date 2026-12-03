import { correctionFieldLabels, displayValue, sourceName, trackFieldLabels, type CorrectableField } from "../governance";
import { formatCount } from "../../shared/lib/number";
import { formatDateTime } from "../../shared/lib/time";
import type {
  ConflictCategory,
  CorrectionEntryDTO,
  CorrectionField,
  CorrectionSourceDTO,
  CurationQueueDTO,
  CurationSourceDTO,
  MatchResultStatus,
  ModelPauseKind,
  ModelState,
  ModelUnavailableReason,
  ProgramState,
  SourceCapability,
  SourceInactiveReason,
  SuppressionDTO,
} from "./api/decoders";

/** 后台状态的一句话。 */
export const programStateText: Record<ProgramState, string> = {
  running: "正在整理",
  waiting_for_scan: "扫描结束后继续",
  idle: "已完成，等待新内容",
  paused: "已暂停",
  disabled: "未启用",
  unavailable: "后台整理未运行",
};

/** 六条程序队列的名字（行名用短名，读屏名与提示用“…队列”）。 */
export const queueNames: Record<CurationQueueDTO["id"], string> = {
  release: "识别",
  artwork: "封面",
  lyrics: "歌词",
  artist_media: "艺人信息",
  fingerprint: "声纹",
  plugin_release: "插件识别",
};

const queuePauseText: Record<NonNullable<CurationQueueDTO["pause_reason"]>, string> = {
  disabled: "未启用",
  paused: "已暂停",
  waiting_for_scan: "等待扫描结束",
  waiting_for_stability: "等待文件复制完成",
  waiting_for_fingerprint: "等待声纹计算完成",
  source_disabled: "来源未启用",
  rate_limited: "限流",
  source_unavailable: "暂时无法连接",
  invalid_response: "返回的数据无效",
  invalid_query: "查询条件无效",
  fingerprint_failed: "无法计算声纹",
};

/** 专辑专属错误：等的是这一张的重试，不是整个来源恢复。 */
const albumRetryReasons = new Set<NonNullable<CurationQueueDTO["pause_reason"]>>(["invalid_response", "invalid_query", "fingerprint_failed"]);

/** 预计时间：不到一分钟写“不到 1 分钟”，一小时内按分钟，再长按小时（保留一位小数）。 */
export function etaText(seconds: number): string {
  if (seconds < 60) return "不到 1 分钟";
  if (seconds < 3600) return `约 ${formatCount(Math.round(seconds / 60))} 分钟`;
  const hours = seconds / 3600;
  return `约 ${hours < 10 ? hours.toFixed(1).replace(/\.0$/, "") : formatCount(Math.round(hours))} 小时`;
}

/**
 * 一条队列的一句话：暂停时写原因（来源限流或连不上时带来源与恢复时刻）；排空写“已完成”；
 * 否则写剩余、实测速度（每分钟多少项）与预计时间，没有速度样本时只写剩余。
 */
export function queueText(queue: CurationQueueDTO, formatTime: (iso: string) => string): string {
  if (queue.inactive_reason !== undefined) {
    if (queue.inactive_reason === "key_missing") {
      const name = queue.missing_key === "application" ? "应用密钥" : queue.missing_key === "user" ? "用户密钥" : "密钥";
      return `未启用，缺少${name}`;
    }
    if (queue.inactive_reason === "source_disabled") return "未启用，来源开关已关闭";
    return `未启用，${sourceInactiveText(queue.inactive_reason) ?? "自动整理未启用"}`;
  }
  if (queue.pause_reason !== null) {
    const reason = queuePauseText[queue.pause_reason];
    const albumRetry = albumRetryReasons.has(queue.pause_reason);
    // 本机算声纹失败时来源是内部的 local_fingerprint，不写出来。
    const source = queue.source === null || queue.pause_reason === "fingerprint_failed" ? "" : `${sourceName(queue.source)} `;
    const until = queue.retry_at === null ? "" : `，约 ${formatTime(queue.retry_at)} ${albumRetry ? "重试此专辑" : "恢复"}`;
    const left = queue.remaining > 0 ? ` · 剩余 ${formatCount(queue.remaining)}` : "";
    return `${source}${reason}${until}${left}`;
  }
  if (queue.remaining === 0) return "已完成";
  const parts = [`剩余 ${formatCount(queue.remaining)}`];
  if (queue.completed_items_per_second !== null) {
    const perMinute = queue.completed_items_per_second * 60;
    parts.push(`每分钟 ${perMinute >= 10 ? formatCount(Math.round(perMinute)) : perMinute.toFixed(1).replace(/\.0$/, "")} 项`);
  }
  if (queue.eta_seconds !== null) parts.push(etaText(queue.eta_seconds));
  return parts.join(" · ");
}

const capabilityText: Record<SourceCapability, string> = {
  release_lookup: "发行",
  recording_lookup: "录音",
  artist_lookup: "艺人",
  cover_art: "封面",
  lyrics: "歌词",
  fingerprint_lookup: "声学指纹",
  artist_image: "艺人图片",
  artist_bio: "艺人简介",
  track_search: "曲目搜索",
  album_search: "专辑搜索",
  album_tracks: "专辑曲表",
  file_id_lookup: "按文件编号查找专辑",
};

/** 一个源能提供什么，如“发行、录音、艺人”。 */
export function capabilitiesText({ capabilities }: Pick<CurationSourceDTO, "capabilities">): string {
  return capabilities.length === 0 ? "没有可用的能力" : capabilities.map((capability) => capabilityText[capability]).join("、");
}

/**
 * 各行自己的不生效原因（总开关关着、启用者不可用写在分组层面，这里返回 null）。
 * 指纹工具、内置应用密钥与密钥几条只对 AcoustID 出现。
 */
export function sourceInactiveText(reason: SourceInactiveReason | null): string | null {
  switch (reason) {
    case "source_disabled":
      return "已停用，后台不会使用。";
    case "fingerprint_unavailable":
      return "此服务器缺少指纹工具（fpcalc），暂时无法使用。";
    case "bundled_key_rejected":
      return "AcoustID 拒绝了 ROOMusic 内置的应用密钥，升级到新版本后即可恢复。";
    case "key_missing":
      return "填写下方密钥后才能使用。";
    case "key_invalid":
      return "密钥无效，请重新填写。";
    case "search_unconfigured":
      return "启用自动整理的管理员尚未在管家设置中选择搜索来源，暂时无法使用。";
    default:
      return null;
  }
}

/** 只读查询不会产生归到该来源名下的修改记录。 */
export function writesOwnChanges({ capabilities }: Pick<CurationSourceDTO, "capabilities">): boolean {
  return capabilities.some((capability) => capability !== "fingerprint_lookup" && capability !== "artist_lookup");
}

/** 插件源（标识 plugin:<id>，M8）。 */
export function isPluginSource(source: Pick<CurationSourceDTO, "id">): boolean {
  return source.id.startsWith("plugin:");
}

/** 一个源会收到什么：内置源按下表；插件源写出它会访问的地址（来自它的清单），查询内容由插件决定。 */
export function sentToSourceText(source: Pick<CurationSourceDTO, "id" | "upstreams">): string {
  if (isPluginSource(source)) return `由插件决定的查询内容，仅发送到 ${(source.upstreams ?? []).join("、") || "它声明的地址"}`;
  return sentToSource[source.id] ?? "查询需要的信息";
}

/** 打开总开关前列出：每个开着的源会收到什么（ADR 0006 第 8 节）。 */
export const sentToSource: Record<string, string> = {
  web_search: "未匹配到外部条目的艺人名称、别名及部分专辑名和曲名（通过管家设置中的对话模型和搜索来源）",
  musicbrainz: "外部编号、条码、ISRC、厂牌与编号、标题与艺人的查询词、由曲目时长推出的光盘目录",
  coverartarchive: "外部编号",
  lrclib: "曲目标题、艺人、专辑名、时长",
  acoustid: "由音频计算出的声学指纹（无法还原为音频）和时长，以及应用密钥和你填写的用户密钥",
  wikidata: "艺人的 MusicBrainz 编号与 Wikidata 条目编号",
  commons: "Wikidata 给出的图片文件名",
  wikipedia: "维基百科的条目名",
  fanarttv: "艺人的 MusicBrainz 编号，以及项目密钥和你填写的个人密钥",
  theaudiodb: "艺人的 MusicBrainz 编号和你填写的密钥",
};

/** 范围撤销里跳过的原因；未知的码给兜底文案，临时性失败提示可以再试。 */
export function skippedReason(code: string): string {
  switch (code) {
    case "revert_conflict":
      return "之后已被修改";
    case "already_reverted":
      return "已撤销";
    case "not_revertible":
      return "无法撤销";
    case "not_found":
      return "目标已不存在";
    case "database_unavailable":
    case "operation_failed":
      return "暂时无法撤销，请重试";
    default:
      return "无法撤销";
  }
}

/** 范围撤销的跳过项按原因归类计数，如“之后又被改动 2 条”。 */
export function skippedSummary(skipped: readonly { code: string }[]): string[] {
  const counts = new Map<string, number>();
  for (const item of skipped) {
    const reason = skippedReason(item.code);
    counts.set(reason, (counts.get(reason) ?? 0) + 1);
  }
  return [...counts].map(([reason, n]) => `${reason} ${n} 条`);
}

const targetText: Record<SuppressionDTO["target_type"], string> = { release: "发行", track: "曲目", release_group: "专辑", artist: "艺人" };

/** 标记的对象类型。 */
export function suppressionTargetText(item: SuppressionDTO): string {
  return targetText[item.target_type];
}

const subjectText: Record<string, string> = {
  artwork: "封面",
  lyrics: "歌词",
  external_link: "外部匹配",
  group_join: "归组",
  // 自动合并的两位艺人（M7 G）：撤销之后不再自动合并。
  artist_merge: "自动合并艺人",
  // 自动合并的两个发行（M7 H）：撤销或不采纳之后不再自动提出合并它们。
  release_merge: "自动合并发行",
};

/** 标记的类别：字段名，或封面、歌词、外部对应、归组；曲目上的标题与艺人（M7 I）写“曲目标题”“曲目艺人”。 */
export function suppressionSubjectText(item: SuppressionDTO): string {
  if (item.target_type === "track" && trackFieldLabels[item.subject] !== undefined) return trackFieldLabels[item.subject] ?? item.subject;
  if (item.subject in correctionFieldLabels) return correctionFieldLabels[item.subject as CorrectableField];
  return subjectText[item.subject] ?? item.subject;
}

/** 列表里隐藏成对标记里按外部编号的那一半（封面、歌词各写两条，清除时一起清除）。 */
export function isPairedIdentityMarker(item: SuppressionDTO): boolean {
  return item.subject === "artwork_source" || item.subject === "lyrics_source";
}

/** 标记的值（不可信文本）：字段的意图写值或“留空”，归组写“归入另一张专辑”，其余写来源与外部编号。 */
export function suppressionValueText(item: SuppressionDTO): string {
  const value = item.value;
  if (item.subject === "group_join") return "归入另一张专辑";
  if (item.subject === "artist_merge") return typeof value["name"] === "string" ? `与“${value["name"]}”合并` : "与另一位艺人合并";
  if (item.subject === "release_merge") return typeof value["title"] === "string" ? `与《${value["title"]}》合并` : "与另一个发行合并";
  if (item.subject in correctionFieldLabels) {
    if (value["mode"] === "null") return "留空";
    const raw = value["value"];
    if (typeof raw === "string" || typeof raw === "number") return displayValue(raw);
    if (Array.isArray(raw) && raw.every((part) => typeof part === "string")) return displayValue(raw as string[], item.subject);
    return "—";
  }
  const source = typeof value["source"] === "string" ? sourceName(value["source"]) : null;
  const external = typeof value["external_id"] === "string" ? value["external_id"] : null;
  return [source, external].filter((part) => part !== null).join(" · ") || "—";
}

// ---- 模型判断（M7 D）----

/** 模型层状态的一句话。 */
export const modelStateText: Record<ModelState, string> = {
  idle: "空闲",
  running: "正在判断",
  waiting_review: "审查恢复后重新审查",
  paused: "已暂停",
  disabled: "未启用",
  waiting_for_scan: "扫描结束后继续",
  limit_reached: "今日用量已达上限，明天继续",
  unavailable: "暂时无法判断",
};

/** 模型层不可用的原因；mine 表示当前管理员就是启用者（原因说的是他自己的设置）。 */
export function modelUnavailableText(reason: ModelUnavailableReason, mine: boolean): string {
  switch (reason) {
    case "not_configured":
      return mine ? "你尚未配置管家的模型接口。" : "启用者尚未配置管家的模型接口。";
    case "key_needs_reentry":
      return mine ? "模型接口的密钥需要重新填写。" : "启用者的模型接口密钥需要重新填写。";
    case "tool_unsupported":
      return mine ? "当前模型不支持工具调用，请更换支持的模型。" : "启用者配置的模型不支持工具调用。";
    case "tool_unsupported_override":
      return mine ? "你在 Agent 设置中将此模型标记为不支持工具调用。请更换模型或修改此设置。" : "启用者在 Agent 设置中将模型标记为不支持工具调用。";
    case "enabler_unavailable":
      return "启用者已不是有效的管理员。重新启用总开关后将由你接管。";
    case "source_disabled":
      return "MusicBrainz 已停用，模型判断需要使用它查询信息。";
    case "provider_error":
      return "模型接口近期出错，稍后将自动重试。";
    case "configuration":
      return "模型接口拒绝了请求。修正配置或测试连接成功后继续。";
    case "provider_quota":
      return "服务商额度或余额不足，将定时自动重试。";
    case "empty_replies":
      return "模型未按要求的格式提交结果，测试连接成功后继续。";
  }
}

/**
 * 模型暂停的具体原因与恢复方式（ADR 0009 第 6.5 节）。detail 是已脱敏的上游说明或本地说明，retryAt 是自动再试或恢复的时刻。
 * 本地每日上限由状态本身（limit_reached）说明，调用方不再重复。
 */
export function modelPauseText(kind: ModelPauseKind, detail: string | null, retryAt: string | null): string {
  const because = detail === null || detail === "" ? "" : `（${detail}）`;
  const at = retryAt === null ? null : formatDateTime(retryAt);
  switch (kind) {
    case "configuration":
      return `模型接口拒绝了请求${because}，修正配置或测试连接成功后继续`;
    case "provider_quota":
      return `服务商额度或余额不足${because}${at === null ? "" : `，${at} 自动再试一次`}`;
    case "temporary":
      return `服务商暂时出错${because}${at === null ? "" : `，${at} 再试`}`;
    case "empty_replies":
      return `${detail || "模型未按要求的格式提交结果"}，测试连接成功后继续`;
    case "daily_limit":
      return `已达每日上限${at === null ? "" : `，${at} 继续`}`;
  }
}

/** 需要启用者去 Agent 设置里处理的原因。 */
export function needsAgentSettings(reason: ModelUnavailableReason | null): boolean {
  return (
    reason === "not_configured" ||
    reason === "key_needs_reentry" ||
    reason === "tool_unsupported" ||
    reason === "tool_unsupported_override" ||
    reason === "configuration" ||
    reason === "empty_replies"
  );
}

/** token 数：整万写“n 万”，否则写原数。 */
export function tokenText(tokens: number): string {
  return tokens % 10_000 === 0 && tokens >= 10_000 ? `${formatCount(tokens / 10_000)} 万` : formatCount(tokens);
}

/** 一个来源的识别结论（ADR 0009 第 4.6 节）。 */
export const matchStatusText: Record<MatchResultStatus, string> = { matched: "已匹配", unmatched: "未匹配", conflict: "有冲突" };

/** 按什么认到的（外部识别里的小标签）。 */
export const matchMethodText: Record<string, string> = {
  acoustid: "声纹",
  tag_id: "标签里的编号",
  isrc: "ISRC",
  artist_credit: "艺人与曲目",
  split_credit: "拆分后的署名",
  album_structure: "专辑结构",
  search: "搜索",
  barcode: "条码",
  catalog_number: "目录号",
  disc_id: "光盘编号",
  model: "模型线索",
  independent_review: "人工复核",
  file_id: "文件编号",
};

/** 未匹配专辑的声纹一步：没走到、用不了、用过（后端结论的原始值）。 */
export const fingerprintStepText: Record<string, string> = { not_reached: "未使用声纹", unavailable: "声纹不可用", used: "已使用声纹" };

// 冲突码与放行时接受的软差异码共用一张表（软差异见 design.md 1.2）。
const matchConflictTexts: Record<string, string> = {
  track_count: "曲数不同",
  media_count_mismatch: "碟数不同",
  video_media_absent: "外部多出视频碟",
  position_conflict: "曲序不一致",
  inferred_positions: "曲号由推断得出",
  flattened_discs: "多张碟片在同一文件夹",
  duration_mismatch: "时长不一致",
  duration_soft: "时长略有出入",
  duration_outlier: "有一首时长相差较大",
  duration_missing: "缺少时长",
  title_mismatch: "标题不一致",
  artist_mismatch: "艺人不一致",
  title_artist_mismatch: "标题和艺人均不一致",
  tag_text_mismatch: "曲名不一致",
  barcode_mismatch: "条码不一致",
  catalog_mismatch: "目录号不一致",
  media_format_mismatch: "介质不同",
  isrc_mismatch: "ISRC 不一致",
  isrc_spread: "ISRC 分属不同发行",
  acoustid_mismatch: "声纹不匹配",
  release_tag_mismatch: "和标签里的发行编号不符",
  mixed_release_tags: "标签里有几个发行编号",
  group_tag_mismatch: "和标签里的发行组编号不符",
  artist_tag_mismatch: "和标签里的艺人编号不符",
  disc_tag_mismatch: "和标签里的光盘编号不符",
  recording_tag_mismatch: "和标签里的录音编号不符",
  track_tag_mismatch: "和标签里的曲目编号不符",
  pseudo_release: "外部条目是译写版",
  existing_link: "已匹配到其他专辑",
  suppressed: "之前已撤销",
  different_release_groups: "同名专辑不在同一组",
  too_many: "候选过多",
  list_truncated: "候选列表不完整",
  ambiguous: "无法区分多个候选",
  request_limit: "查询次数已用完",
};

/** 冲突在哪：已知的代码写成短语，其余写“其他差异”。 */
export function matchConflictText(code: string): string {
  return matchConflictTexts[code] ?? "其他差异";
}

/** 冲突类别（外部匹配页的筛选）：短名放在悬停提示与读屏名里，图标由组件给。 */
export const conflictCategoryLabels: Readonly<Record<ConflictCategory, string>> = {
  structure: "曲目结构不一致",
  duration: "时长不一致",
  text: "标题或艺人不一致",
  identifier: "条码、ISRC 等编号不一致",
  grouping: "无法确定是哪个发行",
  other: "其他差异",
};

const conflictReasonTexts: Record<string, string> = {
  ambiguous_editions: "多个发行都匹配，无法确定是哪一个",
  different_release_groups: "多张同名专辑不在同一个发行组",
};

/** 有冲突的原因：已知的写成一句，其余按冲突代码写“冲突在哪”。 */
export function conflictReasonText(reason: string, conflicts: readonly string[]): string {
  const known = conflictReasonTexts[reason];
  if (known !== undefined) return known;
  if (conflicts.length > 0) return `冲突：${[...new Set(conflicts.map(matchConflictText))].join("、")}`;
  return "与本地不一致";
}

export function shelvedReasonText(code: string, detail: string): string {
  switch (code) {
    case "unhandled": return "模型多次未处理这项任务";
    case "no_result": return "模型未提交结果";
    case "content_too_long": return "内容超过单次请求上限";
    case "item_limit": return "已达到单项用量上限";
    case "request_rejected": return detail || "模型拒绝了请求";
    default: return detail || "模型暂时无法判断";
  }
}

// ---- 模型修正（ADR 0010 第 3 节）----

const modelCorrectionFieldLabels: Record<CorrectionField, string> = {
  album: "专辑名",
  album_artist: "专辑艺人",
  year: "年份",
  release_date: "发行日期",
  label: "厂牌",
  genre: "流派",
  edition: "版本",
  catalog_number: "目录号",
  barcode: "条码",
  title: "曲名",
  artist: "曲目艺人",
  isrc: "ISRC",
  album_type: "专辑类型",
  region: "地区",
  medium: "介质",
  alias: "别名",
  group: "共同专辑名（已停用）",
  lyricist: "作词署名拆分",
  composer: "作曲署名拆分",
  arranger: "编曲署名拆分",
  conductor: "指挥署名拆分",
  performer: "演奏署名拆分",
  producer: "制作人署名拆分",
};

/** 修正的字段名；别名按目标写成“专辑艺人的别名”“曲目艺人的别名”。 */
export function correctionFieldText(entry: Pick<CorrectionEntryDTO, "field" | "track_id">): string {
  if (entry.field === "alias") return entry.track_id === null ? "专辑艺人的别名" : "曲目艺人的别名";
  return modelCorrectionFieldLabels[entry.field];
}

/** 别名参与识别。 */
export function correctionForMatchingOnly(field: CorrectionField): boolean {
  return field === "alias";
}

/** 一处出处拆成三段（不可信文本，按文本节点显示）：文件路径或目录、取自哪里（标签、旧编码、路径段或 CUE 路径段）、引文。 */
export function correctionSourceParts(source: CorrectionSourceDTO): { path: string; where: string; quote: string } {
  if (source.directory !== undefined) {
    return { path: source.directory, where: source.segment === undefined ? "目录名" : `目录名第 ${formatCount(source.segment + 1)} 段`, quote: source.quote };
  }
  let where = "";
  if (source.tag !== undefined) where = source.encoding === undefined ? `标签 ${source.tag}` : `标签 ${source.tag}（按 ${source.encoding} 解码）`;
  if (source.tag !== undefined && source.occurrence_index !== undefined) where += ` 第 ${formatCount(source.occurrence_index + 1)} 项`;
  else if (source.cue_segment !== undefined) where = `CUE 路径第 ${formatCount(source.cue_segment + 1)} 段`;
  else if (source.segment !== undefined) where = `路径第 ${formatCount(source.segment + 1)} 段`;
  const path = source.cue !== undefined && source.cue_segment !== undefined ? source.cue : (source.path ?? "");
  return { path, where, quote: source.quote };
}

/** 一处出处的一句话（读屏名与悬停提示）：文件路径或目录，取自哪个标签、旧编码、路径段或 CUE 路径段，以及引文。 */
export function correctionSourceText(source: CorrectionSourceDTO): string {
  if (source.directory !== undefined) {
    const segment = source.segment === undefined ? "" : ` · 第 ${formatCount(source.segment + 1)} 段`;
    return `目录 ${source.directory}${segment}：“${source.quote}”`;
  }
  const { path, where, quote } = correctionSourceParts(source);
  return `${path}${where === "" ? "" : ` · ${where}`}：「${quote}」`;
}

/** 修正层暂停的原因。rate 是最近完成范围的拒绝率（0–1）。 */
export function correctionPauseText(rate: number | null): string {
  const share = rate === null ? "" : `（${Math.round(rate * 100)}%）`;
  return `核对时被拒绝的比例过高${share}，修正已暂停。请更换整理模型，或在“目录与扫描 › 全库处理”中继续修正。`;
}

