import { existsSync, readdirSync, readFileSync } from "node:fs";
import { dirname, relative, resolve } from "node:path";
import ts from "typescript";
import { describe, expect, it } from "vitest";
import { ARTIST_BIO_SOURCES, ARTIST_IMAGE_SOURCES, ARTIST_WEB_SEARCH_STATES } from "../features/artists/api/decoders";
import { userRoles } from "../features/auth/api/decoders";
import { BACKGROUND_QUEUE_IDS, BACKGROUND_QUEUE_REASONS, BACKGROUND_QUEUE_STATES } from "../features/background/api/decoders";
import { artistRoles } from "../features/catalog/api/artist-summary";
import { ARTISTS_STATES, FIELD_LAYERS, RELEASE_DESCRIPTION_SOURCES } from "../features/catalog/api/decoders";
import {
  ARTIST_WEB_QUEUE_STATES,
  BACKGROUND_CONVERSATION_KINDS,
  CORRECTION_FIELDS,
  CORRECTION_INACTIVE_REASONS,
  CORRECTION_PAUSE_REASONS,
  CURATION_INACTIVE_REASONS,
  MATCH_ENTITIES,
  MATCH_RESULT_STATUSES,
  MATCH_ROUTES,
  MODEL_PAUSE_KINDS,
  MODEL_STATES,
  MODEL_UNAVAILABLE_REASONS,
  PROGRAM_QUEUE_IDS,
  PROGRAM_STATES,
  QUEUE_PAUSE_REASONS,
  QUEUE_STATES,
  REDO_RUN_MODES,
  REDO_RUN_STAGES,
  REDO_STAGE_STATES,
  REDO_STAGES,
  REDO_STATES,
  SOURCE_CAPABILITIES,
  SOURCE_INACTIVE_REASONS,
  SOURCE_KEY_STATUSES,
  SOURCE_REQUIREMENTS,
  SUPPRESSION_TARGETS,
  UNRESOLVED_REASONS,
  UNRESOLVED_STATES,
} from "../features/curation/api/decoders";
import { PLUGIN_CAPABILITIES, PLUGIN_DISABLED_REASONS } from "../features/curation/api/plugins";
import { SOURCE_ORDER_CAPABILITIES } from "../features/curation/api/source-order";
import {
  CLAIM_ACTIONS,
  CLAIM_EFFECTS,
  CLAIM_ITEM_KINDS,
  EXTERNAL_LINK_OBJECTS,
  FIELD_ISSUE_KINDS,
  HANDLER_KINDS,
  ISSUE_STATUSES,
  OPERATION_CHANGE_KINDS,
  OPERATION_GROUP_TYPES,
  OPERATION_SOURCES,
  OPERATION_TARGETS,
  OPERATION_TYPES,
  releaseManualFields,
  REVIEWABLE_ISSUES,
  trackManualFields,
  VERIFICATION_KINDS,
  VERIFICATION_RESOLUTIONS,
  VERIFICATION_STATES,
  MATCH_DISMISSAL_SCOPES,
} from "../features/governance/api/decoders";
import { DONE_CATEGORIES, INBOX_ARTWORK_STATES, INBOX_ITEM_KINDS, INBOX_SOURCE_STATES, OPEN_CATEGORIES } from "../features/inbox/api/decoders";
import { libraryBuckets, memberBuckets, smallBuckets } from "../features/insights/api/decoders";
import { castCodecs, lanDeviceKinds, volumeModes } from "../features/lan-devices/api/decoders";
import {
  analysisStates,
  folderDeployments,
  loudnessModes,
  rootOperationKinds,
  scanModes,
  scanProgressPhases,
  scanProgressUnits,
  scanReportStatuses,
  scanStatuses,
  sonicStatuses,
} from "../features/library/api/decoders";
import { uploadBatchStatuses, uploadFileStates, uploadFolderStatuses } from "../features/library/api/uploads";
import { PROXY_SCHEMES, PROXY_TEST_CODES } from "../features/network/api/decoders";
import { playlistSystemKinds, restorePlacements } from "../features/personal/api/decoders";
import { lyricsSources, trackAnalysisStatuses } from "../features/player/api/decoders";
import { irContainers } from "../features/player/convolution/api";
import { peqBandTypes } from "../features/player/peq/document";
import { lastfmKeySources, scrobbleAccountStates } from "../features/scrobbling/api/decoders";
import { matchFields, matchKinds, matchRoles } from "../features/search/api/decoders";
import {
  conversationKinds,
  endReasons,
  messageRoles,
  nativeSearchSupports,
  planBasisSources,
  planItemDecisions,
  planOutcomeKinds,
  planStatuses,
  probeSteps,
  protocols,
  reasoningEfforts,
  reviewDecisions,
  runStatuses,
  savedProtocols,
  searchSources,
  stewardModes,
  tokenScopes,
  toolCallStatuses,
  toolSupports,
  visionSupports,
} from "../features/steward/api/decoders";
import { reportFixKinds, reportStates, reportVerdicts } from "../features/steward/report/decoders";
import { backupDirectoryStates, backupFailureStages, backupSources, restoreBlockedReasons, restoreResults } from "../features/system/api/decoders";
import { keptReasons, runStates, scopeTypes } from "../features/tagwriteback/api/decoders";
import { LOCALES } from "../shared/i18n";
import { loadApiEnums } from "./api-samples";

/** 会增长的取值：后端的名称 → 前端用到它的常量。后端的取值由 TestAPIEnums 从源码收集，写在 testdata/api-enums.json，两边要一致。 */
const linked: Readonly<Record<string, Readonly<Record<string, readonly string[]>>>> = {
  user_role: { userRoles },
  locale: { LOCALES },
  field_layer: { FIELD_LAYERS },
  artists_state: { ARTISTS_STATES },
  artist_role: { artistRoles },
  artist_image_source: { ARTIST_IMAGE_SOURCES },
  artist_bio_source: { ARTIST_BIO_SOURCES },
  release_description_source: { RELEASE_DESCRIPTION_SOURCES },
  lyrics_source: { lyricsSources },
  release_manual_field: { releaseManualFields },
  track_manual_field: { trackManualFields },
  external_link_object: { EXTERNAL_LINK_OBJECTS },
  handled_by_kind: { HANDLER_KINDS },
  field_issue_kind: { FIELD_ISSUE_KINDS },
  reviewable_issue: { REVIEWABLE_ISSUES },
  issue_status: { ISSUE_STATUSES },
  operation_type: { OPERATION_TYPES, OPERATION_GROUP_TYPES },
  operation_change_kind: { OPERATION_CHANGE_KINDS },
  operation_source: { OPERATION_SOURCES },
  operation_target: { OPERATION_TARGETS },
  claim_item_kind: { CLAIM_ITEM_KINDS },
  claim_action: { CLAIM_ACTIONS },
  claim_effect: { CLAIM_EFFECTS },
  identity_verification_kind: { VERIFICATION_KINDS },
  identity_verification_state: { VERIFICATION_STATES },
  identity_verification_resolution: { VERIFICATION_RESOLUTIONS },
  model_protocol: { protocols, savedProtocols },
  probe_step: { probeSteps },
  tool_support: { toolSupports },
  native_search_support: { nativeSearchSupports },
  vision_support: { visionSupports },
  steward_mode: { stewardModes },
  reasoning_effort: { reasoningEfforts },
  search_source: { searchSources },
  conversation_kind: { conversationKinds },
  run_status: { runStatuses },
  run_end_reason: { endReasons },
  tool_call_status: { toolCallStatuses },
  message_role: { messageRoles },
  plan_basis_source: { planBasisSources },
  plan_outcome_kind: { planOutcomeKinds },
  plan_item_decision: { planItemDecisions },
  plan_status: { planStatuses },
  review_decision: { reviewDecisions },
  token_scope: { tokenScopes },
  report_fix_kind: { reportFixKinds },
  report_state: { reportStates },
  report_verdict: { reportVerdicts },
  plugin_capability: { PLUGIN_CAPABILITIES },
  plugin_disabled_reason: { PLUGIN_DISABLED_REASONS },
  source_capability: { SOURCE_CAPABILITIES },
  source_order_capability: { SOURCE_ORDER_CAPABILITIES },
  source_key_status: { SOURCE_KEY_STATUSES },
  source_inactive_reason: { SOURCE_INACTIVE_REASONS },
  source_requirement: { SOURCE_REQUIREMENTS },
  curation_inactive_reason: { CURATION_INACTIVE_REASONS },
  curation_model_state: { MODEL_STATES },
  curation_model_unavailable_reason: { MODEL_UNAVAILABLE_REASONS },
  curation_model_pause_kind: { MODEL_PAUSE_KINDS },
  program_queue_id: { PROGRAM_QUEUE_IDS },
  program_queue_state: { QUEUE_STATES, PROGRAM_STATES },
  program_queue_pause_reason: { QUEUE_PAUSE_REASONS },
  redo_mode: { REDO_RUN_MODES },
  redo_state: { REDO_STATES },
  redo_stage: { REDO_STAGES, REDO_RUN_STAGES },
  redo_stage_state: { REDO_STAGE_STATES },
  correction_pause_reason: { CORRECTION_PAUSE_REASONS },
  correction_entry_field: { CORRECTION_FIELDS },
  correction_inactive_reason: { CORRECTION_INACTIVE_REASONS },
  match_entity: { MATCH_ENTITIES },
  match_route: { MATCH_ROUTES },
  match_status: { MATCH_RESULT_STATUSES },
  match_dismissal_scope: { MATCH_DISMISSAL_SCOPES },
  match_unresolved_reason: { UNRESOLVED_REASONS },
  match_unresolved_state: { UNRESOLVED_STATES },
  artist_web_queue_state: { ARTIST_WEB_QUEUE_STATES },
  artist_web_search_state: { ARTIST_WEB_SEARCH_STATES },
  suppression_target: { SUPPRESSION_TARGETS },
  background_conversation_kind: { BACKGROUND_CONVERSATION_KINDS },
  inbox_open_category: { OPEN_CATEGORIES },
  inbox_done_category: { DONE_CATEGORIES },
  inbox_source_state: { INBOX_SOURCE_STATES },
  inbox_artwork_state: { INBOX_ARTWORK_STATES },
  inbox_item_kind: { INBOX_ITEM_KINDS },
  root_operation_kind: { rootOperationKinds },
  scan_phase: { scanProgressPhases },
  scan_unit: { scanProgressUnits },
  scan_status: { scanStatuses },
  scan_mode: { scanModes },
  scan_report_status: { scanReportStatuses },
  folder_deployment: { folderDeployments },
  analysis_state: { analysisStates },
  sonic_status: { sonicStatuses },
  loudness_mode: { loudnessModes },
  upload_batch_status: { uploadBatchStatuses },
  upload_file_state: { uploadFileStates },
  upload_folder_status: { uploadFolderStatuses },
  playlist_restore_placement: { restorePlacements },
  playlist_system_kind: { playlistSystemKinds },
  peq_band_type: { peqBandTypes },
  ir_container: { irContainers },
  track_analysis_status: { trackAnalysisStatuses },
  search_match_kind: { matchKinds },
  search_match_field: { matchFields },
  search_match_role: { matchRoles },
  backup_source: { backupSources },
  backup_directory_state: { backupDirectoryStates },
  backup_failure_stage: { backupFailureStages },
  restore_result: { restoreResults },
  restore_blocked_reason: { restoreBlockedReasons },
  scrobbling_account_state: { scrobbleAccountStates },
  scrobbling_key_source: { lastfmKeySources },
  tag_kept_reason: { keptReasons },
  tag_scope_type: { scopeTypes },
  tag_run_state: { runStates },
  insights_library_bucket: { libraryBuckets },
  insights_small_bucket: { smallBuckets },
  insights_member_bucket: { memberBuckets },
  cast_codec: { castCodecs },
  lan_device_volume: { volumeModes },
  lan_device_kind: { lanDeviceKinds },
  proxy_scheme: { PROXY_SCHEMES },
  proxy_test_code: { PROXY_TEST_CODES },
  background_queue_id: { BACKGROUND_QUEUE_IDS },
  background_queue_state: { BACKGROUND_QUEUE_STATES },
  background_queue_reason: { BACKGROUND_QUEUE_REASONS },
};

/** 前端多出的取值，各写理由。 */
const extra: Readonly<Record<string, Readonly<Record<string, string>>>> = {
  OPERATION_GROUP_TYPES: { mixed: "一组里有几种操作时的类型，单条操作没有" },
  savedProtocols: { "": "还没有选过接口协议" },
  REDO_RUN_STAGES: { done: "整次重做已完成，各阶段的列表里没有" },
};

/** 不会单独增长的取值，按取值本身登记，相同的只写一次。 */
const fixed: readonly (readonly [values: readonly string[], reason: string])[] = [
  [["set", "null"], "修正的两种方式：设值、清空"],
  [["zh", "en"], "简介与介绍各存一份中文、一份英文"],
  [["release", "track"], "字段只属于发行或曲目"],
  [["release", "release_group"], "外部编号只有版本与专辑两级"],
  [["release", "release_group_match"], "放宽匹配只列这两种对应"],
  [["source", "model"], "自动修改只来自外部来源或模型"],
  [["program", "model"], "自动整理的批次只分程序与模型"],
  [["auto", "manual"], "艺人名自动得出或人工设定"],
  [["synced", "plain"], "歌词带不带时间"],
  [["aliases", "albums"], "拆分艺人的两种范围，回显请求"],
  [["keep", "different"], "核对的两种结论，回显请求"],
  [["left", "right"], "括号在哪一侧"],
  [["inner", "outer"], "别名在括号内或外"],
  [["supported", "unsupported"], "是否支持"],
  [["idle", "running"], "会话有没有在运行"],
  [["completed", "failed"], "搜索成败"],
  [["succeeded", "failed"], "执行成败"],
  [["completed", "unavailable"], "审查有没有完成"],
  [["low", "medium", "high"], "审查给的风险三档"],
  [["model", "policy"], "审查结论来自模型或固定规则"],
  [["legacy", "normalized"], "搜索索引升级前后"],
  [["musicbrainz", "wikidata"], "艺人编号只接受这两个来源"],
  [["open", "closed"], "GitHub 问题的状态"],
  [["chat", "background"], "问题报告从对话或后台产生"],
  [["active", "disabled"], "音乐目录启用或停用"],
  [["realtime", "scheduled"], "目录变化靠监听或定时检查"],
  [["ready", "partial"], "已生成的扫描报告只有完整与部分两种"],
  [["removed"], "移除目录的回执"],
  [["fnos"], "只有飞牛安装包另外说明权限"],
  [["track", "album", "artist"], "收藏与评分的三种对象"],
  [["artists", "albums", "tracks"], "搜索结果的三类"],
  [["eq", "gte"], "结果总数是准确值或下限"],
  [["restored", "already_present"], "撤销移除的两种结果"],
  [["list", "random"], "播放顺序，回显请求"],
  [["album", "random"], "播放顺序，回显请求"],
  [["write", "restore"], "写入标签或还原"],
  [["ui", "steward"], "从界面或管家发起"],
  [["S1", "S2"], "Sonos 的两代系统"],
  [["off", "auto", "track", "album"], "存在浏览器里的播放设置，不来自后端"],
];

/** 这些常量不是接口取值的全集，只列前端用到的。 */
const subsets: Readonly<Record<string, string>> = {
  artistInitialGroups: "首字母分组：A–Z、假名与 #",
  CORRECTABLE_FIELDS: "编辑发行信息里有控件的字段，全部字段见 releaseManualFields",
};

/** 按固定取值解码的函数（都写成 d.oneOf(…)），以及在它们外面包了一层、取值由调用处给出的函数。 */
const decoders = new Set(["oneOf", "oneOfOrOther"]);
const wrappers = new Set(["mediaSourceOf", "manualFields"]);

const sourceRoot = resolve(import.meta.dirname, "..");
const keyOf = (values: readonly string[]) => [...values].sort().join("|");
const linkedConstants = new Map(Object.values(linked).flatMap((constants) => Object.entries(constants)));
const fixedKeys = new Set(fixed.map(([values]) => keyOf(values)));

const parse = (path: string, text = readFileSync(path, "utf8")) => ts.createSourceFile(path, text, ts.ScriptTarget.Latest, true);

/** 只由文字组成的数组；含展开、变量等其他写法时是 null。 */
function literalsOf(node: ts.Expression): string[] | null {
  if (ts.isAsExpression(node)) return literalsOf(node.expression);
  if (!ts.isArrayLiteralExpression(node)) return null;
  const texts = node.elements.filter(ts.isStringLiteral).map((element) => element.text);
  return texts.length === node.elements.length ? texts : null;
}

/** 顶层数组常量的取值：先在本文件找，再到导入它的文件找；找不到或看不出时是 null。 */
function constantValues(source: ts.SourceFile, name: string): string[] | null {
  for (const statement of source.statements) {
    if (ts.isVariableStatement(statement)) {
      const initializer = statement.declarationList.declarations.find((declaration) => declaration.name.getText() === name)?.initializer;
      if (initializer !== undefined) return literalsOf(initializer);
    } else if (ts.isImportDeclaration(statement) && ts.isStringLiteral(statement.moduleSpecifier)) {
      const bindings = statement.importClause?.namedBindings;
      const path = `${resolve(dirname(source.fileName), statement.moduleSpecifier.text)}.ts`;
      if (bindings !== undefined && ts.isNamedImports(bindings) && bindings.elements.some((element) => element.name.text === name) && existsSync(path)) return constantValues(parse(path), name);
    }
  }
  return null;
}

/** 包装函数里的 d.oneOf(values)：values 是它的参数，取值在调用包装函数的地方核对。 */
function isWrapperParameter(name: string, call: ts.Node): boolean {
  for (let at = call.parent; !ts.isSourceFile(at); at = at.parent) {
    if (ts.isFunctionDeclaration(at) && at.name !== undefined && wrappers.has(at.name.text)) return at.parameters.some((parameter) => parameter.name.getText() === name);
  }
  return false;
}

/** 这一处的取值没有登记时说明原因，登记过的是 null；用到的 fixed 记进 used。 */
function problemOf(source: ts.SourceFile, call: ts.CallExpression, argument: ts.Expression, used: Set<string>): string | null {
  const name = ts.isIdentifier(argument) ? argument.text : null;
  const values = name === null ? literalsOf(argument) : constantValues(source, name);
  const registered = name === null ? undefined : linkedConstants.get(name);
  if (registered !== undefined) return values === null || keyOf(values) === keyOf(registered) ? null : `${name} 与登记的同名常量取值不同，请换个名字`;
  if (name !== null && (Object.hasOwn(subsets, name) || isWrapperParameter(name, call))) return null;
  if (values === null) return `${argument.getText()} 看不出取值，请提成顶层的数组常量`;
  used.add(keyOf(values));
  return fixedKeys.has(keyOf(values)) ? null : `${name ?? "行内取值"}（${values.join("、")}）没有登记`;
}

function problemsIn(source: ts.SourceFile, used = new Set<string>()): string[] {
  const problems: string[] = [];
  const visit = (node: ts.Node): void => {
    if (ts.isCallExpression(node) && node.arguments[0] !== undefined) {
      const callee = node.expression;
      if (ts.isPropertyAccessExpression(callee) ? decoders.has(callee.name.text) : wrappers.has(callee.getText())) {
        const problem = problemOf(source, node, node.arguments[0], used);
        if (problem !== null) problems.push(`${relative(sourceRoot, source.fileName)}:${source.getLineAndCharacterOfPosition(node.getStart()).line + 1} ${problem}`);
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(source);
  return problems;
}

describe("前后端取值一致", () => {
  const backend = loadApiEnums();

  it("后端导出的名称与这里登记的一致", () => {
    expect(Object.keys(linked).sort()).toEqual(Object.keys(backend).sort());
  });

  it.each(Object.entries(linked).flatMap(([name, constants]) => Object.entries(constants).map(([constant, values]) => ({ name, constant, values }))))(
    "$constant 与后端 $name 的取值一致",
    ({ name, constant, values }) => {
      const given = backend[name] ?? [];
      expect(given.filter((value) => !values.includes(value)), "后端会给出、前端不认识的取值：补进常量，并写界面文字").toEqual([]);
      expect(values.filter((value) => !given.includes(value)), "后端不会给出的取值：从常量和界面里删掉，确实要留的写进 extra").toEqual(Object.keys(extra[constant] ?? {}));
    },
  );

  it("每处按固定取值的解码都登记过，登记的都还在用", () => {
    const used = new Set<string>();
    const files = readdirSync(sourceRoot, { recursive: true, encoding: "utf8" }).filter((name) => /\.tsx?$/.test(name) && !/\.test\.tsx?$/.test(name) && !name.startsWith("test/"));
    const problems = files.flatMap((name) => problemsIn(parse(resolve(sourceRoot, name)), used));
    expect(problems, "会增长的取值提成常量，登记到 linked，并让后端 TestAPIEnums 导出；不会增长的登记到 fixed，写明原因").toEqual([]);
    expect(fixed.filter(([values]) => !used.has(keyOf(values))), "fixed 里已经没有地方使用的登记").toEqual([]);
  });

  it.each([
    ['d.oneOf(["甲", "乙"] as const)', "行内取值（甲、乙）没有登记"],
    ['const kinds = ["甲", "乙"] as const; d.oneOfOrOther(kinds)', "kinds（甲、乙）没有登记"],
    ['d.oneOf([...userRoles, "甲"])', '[...userRoles, "甲"] 看不出取值，请提成顶层的数组常量'],
    ['const userRoles = ["甲"] as const; d.oneOf(userRoles)', "userRoles 与登记的同名常量取值不同，请换个名字"],
    ['mediaSourceOf(["甲"])', "行内取值（甲）没有登记"],
    ["function other(values: readonly string[]) { return d.oneOf(values); }", "values 看不出取值，请提成顶层的数组常量"],
  ])("查得出：%s", (text, problem) => {
    expect(problemsIn(parse(resolve(sourceRoot, "例子.ts"), text))).toEqual([`例子.ts:1 ${problem}`]);
  });

  it.each(['d.oneOf(["null", "set"])', "d.oneOf(userRoles)", "function mediaSourceOf(values: readonly string[]) { return d.oneOf(values); }", 'oneOf(["甲"], value)'])("不误报：%s", (text) => {
    expect(problemsIn(parse(resolve(sourceRoot, "例子.ts"), text))).toEqual([]);
  });
});
