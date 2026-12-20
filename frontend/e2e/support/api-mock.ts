import type { Request, Route } from "@playwright/test";
import { decodeCatalogState, type CatalogStateDTO, type ReleaseDescriptionDTO, type ReleaseGroupSummaryWithAddedAtDTO } from "../../src/features/catalog/api/decoders";
import { decodeRootList, type DiagnosticsPageDTO, type RootListItemDTO, type RootOperationDTO, type ScanDTO, type ScanReportDTO, type ScanScheduleDTO } from "../../src/features/library/api/decoders";
import type { RecentReleaseDTO } from "../../src/features/listening/api/decoders";
import type { MemberDTO } from "../../src/features/members/api/decoders";
import type { MediaLang } from "../../src/shared/api/media-text";
import { loadApiSample, sampleBody } from "../../src/test/api-samples";
import { songVersionsPage } from "../../src/test/song-data";
import {
  albumGroups,
  catalogDataOf,
  failure,
  releaseDetailFor,
  respondToGroupComparison,
  respondToGroupDetail,
  respondToGroupList,
  respondToLibraryTotals,
  respondToRecentlyAdded,
  respondToReleaseDetail,
  respondToReleaseEvidence,
  type CatalogData,
} from "../../src/test/catalog-data";
import {
  governanceDataOf,
  respondToClaim,
  respondToClaimHints,
  respondToClaimPreview,
  respondToClaimRelease,
  respondToClaims,
  respondToCorrect,
  respondToCorrections,
  respondToGroupChange,
  respondToGroupDefault,
  respondToIssueReview,
  respondToIssues,
  respondToAdoptNames,
  respondToOperationGroups,
  respondToOperations,
  respondToReleaseIssues,
  respondToRevert,
  type GovernanceData,
} from "../../src/test/governance-data";
import {
  curationDataOf,
  respondToCurationOperationRevert,
  respondToExternalMatch,
  respondToMatchDismissal,
  respondToPluginCandidates,
  respondToCurationUnmatched,
  respondToCancelRedoRun,
  respondToClearSuppression,
  respondToCurationBatch,
  respondToCurationBatches,
  respondToCurationClassifications,
  respondToCurationProgress,
  respondToCurationSettings,
  respondToCurationSources,
  respondToScopeRevert,
  respondToSetCurationSource,
  respondToSetCurationSourceKey,
  respondToSuppressions,
  respondToAcceptException,
  respondToDeclineException,
  respondToCurationConflicts,
  respondToMatchSelection,
  respondToMatchResults,
  respondToRelaxedCounts,
  respondToRelaxedMatches,
  respondToRelaxedRevert,
  respondToCorrections as respondToModelCorrections,
  respondToCorrectionRevert,
  respondToCorrectionSummary,
  respondToCorrectionRetry,
  respondToCorrectionRefill,
  respondToRedoCorrections,
  respondToRedoJudgements,
  respondToRedoPreview,
  respondToRequeryAll,
  respondToStartRedoRun,
  respondToCurationConversations,
  respondToUpdateCurationSettings,
  type CurationData,
} from "../../src/test/curation-data";
import { respondToInbox } from "../../src/test/inbox-data";
import { personalTracksOf, personalDataOf, respondToPersonal, type PersonalData } from "../../src/test/personal-data";
import { respondToSearch, searchDataOf, type SearchData } from "../../src/test/search-data";
import { backupFileAt, backupNotFound, respondToSystem, systemDataOf, type SystemData } from "../../src/test/system-data";
import { artistCatalogState, artistSummaryOriginError, artistError, respondToArtistFavorites, respondToArtists, respondToArtistSummaries, type ArtistData } from "../../src/test/artist-data";
import { zonesMock } from "./zones";
import { LAN_DEVICE_API, lanDevicesMock } from "./lan-devices";
import { gradientPng } from "./png";
import { demoPlugin, PLUGINS_API, pluginsMock } from "./plugins";

// 受控后端：用后端集成测试产出的真实响应样本回答 /api/v1/*，并保持必要的状态（会话、目录、扫描、成员），
// 让页面能走完整的流程。这里只实现冒烟需要的行为；幂等重放、请求丢失等细节由 Vitest 的页面级测试覆盖。
// 注意：e2e 运行在 Node 里，不能导入会连带导入 *.module.css 的应用代码，所以只做类型导入，种子数据取自样本。

type Role = "admin" | "user";
type Handled = { status: number; body: unknown; headers?: Record<string, string> } | "abort";
/** locale 是账号语言；替身默认已是简体中文，不触发首次补写。 */
type Account = { id: string; password: string; role: Role; locale?: "zh-CN" | "en" | null };

export type MockOptions = {
  /** 初始是否需要初始化（全新库）。 */
  setupRequired?: boolean;
  /** 初始会话的用户名；缺省为未登录。curator 是管理员，listener 是成员。 */
  signedInAs?: "curator" | "listener" | null;
  /** 前几次读取初始化状态返回 503（用来测试整页错误与重试）。 */
  failSetupStatusTimes?: number;
};

export type RecordedCall = { method: string; path: string; search: string; body: unknown; idempotencyKey: string | null };

/**
 * 专辑数据（列表、组详情、版本详情、完整证据）与接口行为同 Vitest 的替身共用 catalog-data.ts：groups 是列表的全部组（已按接口的顺序排好，
 * 接口只做筛选与分页）；没有专门登记的组、版本与证据按列表里的摘要合成，特别安排的（多版本、长内容、被重扫掉的版本）登记进对应的 Map。
 */
export type ApiMock = CatalogData & {
  /** 单播放区协议替身；界面用例显式登记非目录曲目。 */
  zones: ReturnType<typeof zonesMock>;
  /** 局域网设备管理员接口的替身：设置与设备行；用例可放入 SlimProto 播放器、设定端口占用。 */
  lanDevices: ReturnType<typeof lanDevicesMock>;
  /** 管理员对发行与专辑的受治理操作（字段修正、归组、默认版本、撤销、操作记录）的状态与行为，与上面的专辑数据共用：修改会反映到列表与详情。 */
  governance: GovernanceData;
  /** 自动整理的管理员接口（M7 E1）：批次计数与范围撤销用上面的操作记录。默认从未打开、曲库里没有可整理的发行。 */
  curation: CurationData;
  /** 收藏与歌单按当前会话的用户 ID 隔离；seed helper 与 Vitest 共用。 */
  personal: PersonalData;
  /** 搜索结果须按完整查询显式登记，未登记返回 404。 */
  search: SearchData;
  /** 艺人模拟仅由艺人用例启用，旧用例的默认响应保持不变。 */
  artists: ArtistData | null;
  descriptionsByLang: Map<string, Partial<Record<MediaLang, ReleaseDescriptionDTO>>>;
  /** “设置 › 备份”：版本、备份状态与文件列表、删除与批量删除、自动清理规则（只有管理员）；行为与 Vitest 的替身共用 system-data.ts。 */
  system: SystemData;
  /** 可推进 epoch 验证 preparing → ready，不依赖真实等待。 */
  catalogState: CatalogStateDTO;
  setupRequired: boolean;
  /** 当前会话的用户名；null 表示没有有效会话。 */
  session: string | null;
  accounts: Map<string, Account>;
  roots: RootListItemDTO[];
  operations: RootOperationDTO[];
  users: MemberDTO[];
  scans: Map<string, ScanDTO>;
  activeScanId: string | null;
  scanSchedule: ScanScheduleDTO;
  /** 报告保留完整新增列表，接口按请求分页；只有管理员可读。 */
  scanReports: Map<string, ScanReportDTO>;
  /** 最近新增的可见组，接口按加入时间排序并限制八项。 */
  recentlyAdded: ReleaseGroupSummaryWithAddedAtDTO[];
  diagnostics: Map<string, DiagnosticsPageDTO>;
  /** 封面接口对这些资源 ID 返回 404（图片加载失败）；其他资源返回一张合成的渐变 PNG。 */
  brokenArtworks: Set<string>;
  /** 运行中的扫描被读取这么多次之后变为终态（不依赖真实时间）；null 表示永远运行。 */
  scanFinishesAfterReads: number | null;
  /** 新建的扫描结束时的终态。incomplete 会带一条诊断。 */
  scanOutcome: "succeeded" | "incomplete";
  /** 对这些“方法 路径”返回 403（路径不含查询串）。 */
  forbid: Set<string>;
  /** 当前用户的最近播放（最近的在前，最多 8 个）；只有一个会话，所以不按用户区分。 */
  recentPlays: RecentReleaseDTO[];
  /** 是否有任何播放记录：true 而 recentPlays 为空表示播放过的曲目都已不在资料库里。清除历史后为 false。 */
  hasPlayHistory: boolean;
  /** 已收到的接口调用，按先后顺序；页面诊断的上传不在其中（见 clientDiagnostics）。 */
  calls: RecordedCall[];
  /** 页面诊断的上传（client-events 的请求体）与现场检查的回传（原始 multipart 文本），按先后顺序。 */
  clientDiagnostics: { path: string; body: unknown }[];
  /** 会话在服务端失效（过期或被撤销）：之后的受保护请求得到 401。 */
  expireSession: () => void;
  /** 预置一个扫描；缺省是运行中，withActive 为 true 时同时作为活动扫描。 */
  seedScan: (overrides?: Partial<ScanDTO>, withActive?: boolean) => ScanDTO;
  /** 预置最近播放：取 groups 里最前面的 count 个专辑组（先设置 groups 再调用），第一个最近播放，每个晚一小时。 */
  seedRecentPlays: (count: number) => RecentReleaseDTO[];
  /** 预置 count 个已结束的扫描：状态轮流为成功、失败、不完整、已取消（失败与不完整带诊断），开始时间依次晚一分钟，最后一个最新。 */
  seedHistory: (count: number) => ScanDTO[];
  callsTo: (method: string, path: string | RegExp) => RecordedCall[];
};

const historyStatuses = ["succeeded", "failed", "incomplete", "canceled"] as const;

const uuidOf = (prefix: string, index: number) => `00000000-0000-4000-8000-${prefix}${String(index).padStart(11, "0")}`;
const sample = (name: string): Handled => {
  const { status, body } = loadApiSample(name);
  return { status, body };
};
const json = (body: unknown, status = 200): Handled => ({ status, body });
const notFound = (message: string): Handled => json({ error: { code: "not_found", message }, request_id: "sample-request" }, 404);
const idIn = (path: string, segment: string): string => new RegExp(`/${segment}/([^/?]+)`).exec(path)?.[1] ?? "";

function seedRoots(): RootListItemDTO[] {
  return decodeRootList(sampleBody("library-roots/list")).items;
}

/** 仅暴露拦截器真正使用的端口，Vitest 可执行同一路由回调而不启动浏览器。 */
export type ApiMockRoute = Pick<Route, "fulfill" | "abort"> & { request: () => Pick<Request, "url" | "method" | "headers" | "postData" | "postDataJSON"> };
type ApiMockContext = { route: (pattern: string, handler: (route: ApiMockRoute) => Promise<void>) => Promise<unknown> };

export async function installApiMock(context: ApiMockContext, options: MockOptions = {}): Promise<ApiMock> {
  const { setupRequired = false, signedInAs = null, failSetupStatusTimes = 0 } = options;
  const lanDevices = lanDevicesMock();
  const plugins = pluginsMock();
  const mock: ApiMock = {
    lanDevices,
    zones: zonesMock((id) => mock.personal.tracks.get(id) ?? personalTracksOf(mock).find((track) => track.track_id === id)),
    search: searchDataOf(),
    artists: null,
    descriptionsByLang: new Map(),
    system: systemDataOf(),
    catalogState: decodeCatalogState(sampleBody("search/catalog-status-ready")),
    setupRequired,
    session: signedInAs,
    accounts: setupRequired
      ? new Map()
      : new Map<string, Account>([
          // ID 与 users/list 样本里同名成员的 ID 一致，成员页才能按 ID 标出“你”。
          ["curator", { id: "00000000-0000-4000-8000-000000000002", password: "curator-password", role: "admin" }],
          ["listener", { id: "00000000-0000-4000-8000-000000000003", password: "listener-password", role: "user" }],
        ]),
    roots: seedRoots(),
    operations: (sampleBody("library-root-operations/list") as { items: RootOperationDTO[] }).items,
    users: (sampleBody("users/list") as { items: MemberDTO[] }).items,
    scans: new Map(),
    activeScanId: null,
    scanSchedule: { enabled: true, hour: 4 },
    scanReports: new Map(),
    recentlyAdded: [],
    diagnostics: new Map(),
    // 默认 12 个专辑：三分之二有封面，每第 4 个需要关注，第 5 个有两个版本。
    ...catalogDataOf(albumGroups(12, (index) => ({ artwork: index % 3 !== 0, attention_count: index % 4 === 0 ? 1 : 0, release_count: index === 5 ? 2 : 1 }))),
    // 占位：治理数据必须引用 mock 本身（测试会改写 mock.groups 等字段），所以对象建好之后马上换成真正的。
    governance: governanceDataOf(catalogDataOf()),
    curation: curationDataOf(),
    personal: personalDataOf(),
    recentPlays: [],
    hasPlayHistory: false,
    brokenArtworks: new Set(),
    scanFinishesAfterReads: 2,
    scanOutcome: "succeeded",
    forbid: new Set(),
    calls: [],
    clientDiagnostics: [],
    expireSession: () => {
      mock.session = null;
    },
    seedScan: (overrides = {}, withActive = false) => {
      const index = mock.scans.size + 1;
      const scan: ScanDTO = {
        id: uuidOf("d", index),
        scan_run_id: uuidOf("d", index),
        status: "running",
        mode: "incremental",
        trigger: "manual",
        started_at: "2026-01-02T00:00:00Z",
        finished_at: null,
        cancel_requested_at: null,
        diagnostics: { total: 0, counts: [] },
        progress: null,
        root_progress: null,
        report_status: "legacy",
        skipped_files: null,
        ...overrides,
      };
      mock.scans.set(scan.id, scan);
      if (withActive) mock.activeScanId = scan.id;
      return scan;
    },
    seedRecentPlays: (count) => {
      mock.recentPlays = mock.groups.slice(0, count).map((group, index) => ({
        group_id: group.id,
        release: group.representative,
        last_played_at: new Date(Date.UTC(2026, 0, 2, 12, 0, 0) - index * 3_600_000).toISOString().replace(".000Z", "Z"),
        last_track: { id: uuidOf("c", index + 1), title: `Track ${index + 1}` },
      }));
      mock.hasPlayHistory = mock.recentPlays.length > 0;
      return mock.recentPlays;
    },
    seedHistory: (count) =>
      Array.from({ length: count }, (_, index) => {
        const status = historyStatuses[index % historyStatuses.length] ?? "succeeded";
        const startedAt = Date.UTC(2026, 0, 1, 0, index);
        return mock.seedScan({
          status,
          started_at: new Date(startedAt).toISOString(),
          finished_at: new Date(startedAt + 90_000).toISOString(),
          cancel_requested_at: status === "canceled" ? new Date(startedAt + 30_000).toISOString() : null,
          diagnostics: status === "failed" || status === "incomplete" ? (sampleBody("scans/get-failed") as ScanDTO).diagnostics : { total: 0, counts: [] },
        });
      }),
    callsTo: (method, path) =>
      mock.calls.filter((call) => call.method === method && (typeof path === "string" ? call.path === path : path.test(call.path))),
  };

  mock.governance = governanceDataOf(mock);
  mock.curation = curationDataOf(mock.governance);
  mock.personal = personalDataOf(mock);

  let setupStatusFailures = failSetupStatusTimes;
  let clock = 100;
  let counter = 10;
  const now = () => new Date(Date.UTC(2026, 0, 2, 0, 0, clock++)).toISOString();
  // 备份的种子是 2026-11 的文件，新备份要排在它们之后，所以用自己的时钟。
  const systemNow = () => new Date(Date.UTC(2026, 10, 6, 4, 0, clock++)).toISOString().replace(".000Z", "Z");
  const scanReads = new Map<string, number>();
  const cancelReads = new Map<string, number>();

  const viewer = () => {
    const account = mock.session === null ? undefined : mock.accounts.get(mock.session);
    return mock.session === null || account === undefined ? null : { id: account.id, username: mock.session, role: account.role, locale: account.locale === undefined ? "zh-CN" : account.locale };
  };
  // 普通成员只能看到目录序号，不能收到管理员目录身份。
  const scanForViewer = (scan: ScanDTO | null): ScanDTO | null => {
    if (scan === null || viewer()?.role === "admin" || scan.root_progress == null) return scan;
    return { ...scan, root_progress: { index: scan.root_progress.index, total: scan.root_progress.total } };
  };
  /** 受保护接口的门：未登录 401；被指定禁止或角色不够 403；否则交给处理器。 */
  const guarded = (method: string, path: string, requireAdmin: boolean, handler: () => Handled): Handled => {
    const current = viewer();
    if (current === null) return sample("errors/unauthorized");
    if (mock.forbid.has(`${method} ${path}`) || (requireAdmin && current.role !== "admin")) return sample("errors/forbidden");
    return handler();
  };

  const finishScan = (scan: ScanDTO, status: ScanDTO["status"]): ScanDTO => {
    const incomplete = status === "incomplete";
    const diagnostics = incomplete ? (sampleBody("scans/diagnostics") as DiagnosticsPageDTO) : null;
    const finished: ScanDTO = {
      ...scan,
      status,
      finished_at: now(),
      diagnostics: diagnostics === null ? scan.diagnostics : diagnostics.summary,
    };
    mock.scans.set(scan.id, finished);
    if (diagnostics !== null) mock.diagnostics.set(scan.id, diagnostics);
    if (mock.activeScanId === scan.id) mock.activeScanId = null;
    return finished;
  };

  const recordOperation = (item: Omit<RootOperationDTO, "id" | "created_at">) => {
    mock.operations.unshift({ id: uuidOf("b", counter++), created_at: now(), ...item });
  };

  const handle = (method: string, path: string, headers: Record<string, string>, body: unknown, search: URLSearchParams, requestOrigin: string, invalidJSON: boolean, requestURL: URL): Handled => {
    const key = `${method} ${path}`;
    if (key === "GET /api/v1/admin/diagnostics") {
      return guarded(method, path, true, () => ({ status: 200, body: sampleBody("diagnostics/admin"), headers: { "Cache-Control": "no-store" } }));
    }
    if (mock.artists !== null && /^\/api\/v1\/(artists(?:\/|$)|artist-candidates$)/.test(path)) {
      const artists = mock.artists;
      const requireAdmin = method !== "GET" || path.endsWith("/merged-sources") || path.endsWith("/bio") || path === "/api/v1/artist-candidates";
      return guarded(method, path, requireAdmin, () => respondToArtists(artists, method, requestURL, body, headers["idempotency-key"] ?? null));
    }
    if (mock.artists !== null) {
      const artists = mock.artists;
      const artistLookup = path === "/api/v1/me/favorites/lookup" && body !== null && typeof body === "object" && "artist_ids" in body && Array.isArray(body.artist_ids) && body.artist_ids.length > 0;
      if (/^\/api\/v1\/me\/favorites\/artists(?:\/|$)/.test(path) || artistLookup) {
        return guarded(method, path, false, () => respondToArtistFavorites(artists, method, new URL(`${path}?${search}`, "http://mock.local"), body, viewer()?.id));
      }
      if (key === "POST /api/v1/tracks/summaries") {
        const error = artistSummaryOriginError(headers.origin ?? null, requestOrigin);
        if (error !== null) return error;
        return guarded(method, path, false, () => invalidJSON ? artistError("invalid_json", 400) : respondToArtistSummaries(artists, body));
      }
    }
    if (/^\/api\/v1\/me\/(favorites|playlists)(\/|$)/.test(path)) {
      if (mock.forbid.has(key)) return guarded(method, path, false, () => sample("errors/forbidden"));
      return respondToPersonal(mock.personal, viewer()?.id ?? null, { method, path: `${path}?${search}`, body, idempotencyKey: headers["idempotency-key"] ?? null });
    }
    // 下载（GET 单份）在路由层直接给附件；这里是读取、立即备份、删除、批量删除、保存清理规则与恢复。写请求先查同源，再查身份。
    if (
      path === "/api/v1/system/version" ||
      path === "/api/v1/system/backups" ||
      (method !== "GET" && path.startsWith("/api/v1/system/backups/")) ||
      /^\/api\/v1\/system\/backups\/[^/]+\/restore$/.test(path)
    ) {
      if (method !== "GET") {
        const origin = headers.origin ?? null;
        if (origin === null) return json({ error: { code: "origin_required", message: "无法验证请求来源。" }, request_id: "sample-request" }, 403);
        if (origin !== requestOrigin) return sample("errors/origin-forbidden");
      }
      return guarded(method, path, true, () =>
        invalidJSON
          ? json({ error: { code: "invalid_json", message: "请求体不是有效的 JSON" }, request_id: "sample-request" }, 400)
          : (respondToSystem(mock.system, method, path, systemNow, body) ?? sample("errors/method-not-allowed")),
      );
    }
    switch (key) {
      case "GET /api/v1/setup/status":
        if (setupStatusFailures > 0) {
          setupStatusFailures -= 1;
          return sample("errors/database-unavailable");
        }
        return json({ setup_required: mock.setupRequired });
      case "POST /api/v1/setup/admin": {
        if (!mock.setupRequired) return sample("errors/setup-closed");
        const { username, password } = body as { username: string; password: string };
        const id = uuidOf("e", counter++);
        mock.accounts.set(username, { id, password, role: "admin", locale: null });
        mock.users = [...mock.users, { id, username, role: "admin", disabled: false, created_at: now() }];
        mock.setupRequired = false;
        return json({ id, username, role: "admin", locale: null }, 201);
      }
      case "GET /api/v1/auth/me": {
        const current = viewer();
        return current === null ? sample("errors/unauthorized") : json(current);
      }
      case "POST /api/v1/auth/login": {
        const { username, password } = body as { username: string; password: string };
        const account = mock.accounts.get(username);
        const disabled = mock.users.find((user) => user.username === username)?.disabled === true;
        if (account === undefined || account.password !== password || disabled) return sample("errors/invalid-credentials");
        mock.session = username;
        return json({ id: account.id, username, role: account.role, locale: account.locale === undefined ? "zh-CN" : account.locale });
      }
      case "PUT /api/v1/auth/me/locale": {
        const account = mock.session === null ? undefined : mock.accounts.get(mock.session);
        if (account === undefined) return sample("errors/unauthorized");
        const locale = (body as { locale?: unknown } | null)?.locale;
        if (locale !== "zh-CN" && locale !== "en") return json({ error: { code: "invalid_input", message: "语言无效。" }, request_id: "mock" }, 400);
        account.locale = locale;
        return { status: 204, body: null };
      }
      case "POST /api/v1/auth/logout":
        mock.session = null;
        return sample("auth/logout");
      case "POST /api/v1/auth/password": {
        // 先校验新密码；成员再核对当前密码，管理员跳过。当前会话成功后保留。
        const account = mock.session === null ? undefined : mock.accounts.get(mock.session);
        if (account === undefined) return sample("errors/unauthorized");
        const { current_password: current, new_password: next } = body as { current_password?: string; new_password: string };
        if (!/^[\x20-\x7E]{6,72}$/.test(next)) return sample("errors/invalid-input-password");
        if (account.role !== "admin" && account.password !== current) return sample("errors/current-password-incorrect");
        account.password = next;
        return sample("auth/password-changed");
      }
      case "GET /api/v1/search":
      case "GET /api/v1/search/suggestions":
        return guarded(method, path, false, () => respondToSearch(mock.search, path, search));
      case "GET /api/v1/catalog/status":
        return guarded(method, path, false, () => json(mock.artists === null ? mock.catalogState : artistCatalogState(mock.artists)));
      case "GET /api/v1/catalog/stats":
        return guarded(method, path, false, () => sample("catalog/stats"));
      case "GET /api/v1/audio-analysis/progress":
        return guarded(method, path, false, () => sample("audio-analysis/progress"));
      case "GET /api/v1/playback/formats":
        return guarded(method, path, false, () => sample("playback/formats"));
      case "GET /api/v1/me/plays/recent-releases":
        return guarded(method, path, false, () => json({ items: mock.recentPlays, has_history: mock.hasPlayHistory }));
      case "DELETE /api/v1/me/plays":
        return guarded(method, path, false, () => {
          const deleted = mock.recentPlays.length;
          mock.recentPlays = [];
          mock.hasPlayHistory = false;
          return json({ deleted });
        });
      case "GET /api/v1/release-groups/recently-added":
        return guarded(method, path, false, () => respondToRecentlyAdded(mock.recentlyAdded));
      case "GET /api/v1/release-groups":
        return guarded(method, path, false, () => respondToGroupList(mock.groups, search));
      case "GET /api/v1/tracks":
        return guarded(method, path, false, () => json(songVersionsPage()));
      case "GET /api/v1/catalog/totals":
        return guarded(method, path, false, () => respondToLibraryTotals(mock.groups));
      case "GET /api/v1/library-folders":
        return guarded(method, path, true, () => {
          const requested = search.get("path");
          if (requested === null || requested === "/") return json({
            path: "/", parent: null, can_go_up: false, registered: false, selectable: false, truncated: false, deployment: "docker", empty: false,
            items: [{ name: "music", path: "/music", registered: false, selectable: true }],
          });
          if (requested === "/music") return sample("library-folders/root");
          if (requested === "/music/classical-a") return sample("library-folders/child");
          return sample("errors/invalid-library-folder");
        });
      case "GET /api/v1/library-roots":
        return guarded(method, path, true, () => json({ items: mock.roots }));
      case "GET /api/v1/library-root-operations":
        return guarded(method, path, true, () => json({ items: mock.operations }));
      case "POST /api/v1/library-roots":
        return guarded(method, path, true, () => {
          if (!headers["idempotency-key"]) return sample("errors/invalid-input-missing-idempotency-key");
          const { path: requested } = body as { path: string };
          if (!requested.startsWith("/music/")) return sample("errors/invalid-library-path");
          const name = requested.split("/").filter(Boolean).pop() ?? requested;
          let root = mock.roots.find((candidate) => candidate.name === name);
          if (root === undefined) {
            root = { id: uuidOf("a", counter++), path: name, name, status: "active", revision: 1, created_at: now(), updated_at: now(), excluded_paths: [], track_count: 0, scan_watch_mode: null, poll_interval_minutes: 60, tag_writeback_enabled: false, writable: true };
            mock.roots = [...mock.roots, root];
          }
          recordOperation({ operation: "create", status: "succeeded", root_id: root.id, revision: root.revision });
          return json({ id: root.id, name: root.name, status: root.status, revision: root.revision }, 201);
        });
      case "GET /api/v1/scans/active":
        return guarded(method, path, false, () => json({ scan: scanForViewer(mock.activeScanId === null ? null : (mock.scans.get(mock.activeScanId) ?? null)) }));
      case "GET /api/v1/scans":
        return guarded(method, path, true, () => {
          const page = Number(search.get("page") ?? "1");
          const pageSize = Number(search.get("page_size") ?? "20");
          if (!Number.isInteger(page) || page < 1 || !Number.isInteger(pageSize) || pageSize < 1 || pageSize > 100) {
            return sample("errors/invalid-pagination");
          }
          // 开始时间倒序，同一时间按 ID 倒序，与后端一致。
          const ordered = [...mock.scans.values()].sort((left, right) =>
            left.started_at === right.started_at ? (left.id < right.id ? 1 : -1) : left.started_at < right.started_at ? 1 : -1,
          );
          return json({
            items: ordered.slice((page - 1) * pageSize, page * pageSize),
            pagination: { page, page_size: pageSize, total: ordered.length },
          });
        });
      case "POST /api/v1/scans":
        return guarded(method, path, true, () => {
          const existing = mock.activeScanId === null ? undefined : mock.scans.get(mock.activeScanId);
          if (existing !== undefined) return json(existing, 200);
          const mode = (body as { mode?: ScanDTO["mode"] } | undefined)?.mode ?? "incremental";
          return json(mock.seedScan({ started_at: now(), mode }, true), 202);
        });
      case "GET /api/v1/scan-schedule":
        return guarded(method, path, true, () => json(mock.scanSchedule));
      case "PUT /api/v1/scan-schedule":
        return guarded(method, path, true, () => {
          const { enabled, hour } = body as ScanScheduleDTO;
          mock.scanSchedule = { enabled, hour };
          return json(mock.scanSchedule);
        });
      case "GET /api/v1/users":
        return guarded(method, path, true, () => json({ items: mock.users }));
      case "POST /api/v1/users":
        return guarded(method, path, true, () => {
          const { username, password } = body as { username: string; password: string };
          if (username.trim() === "" || !/^[\x20-\x7E]{6,72}$/.test(password)) return sample("errors/invalid-input");
          if (mock.users.some((user) => user.username === username)) return sample("errors/username-taken");
          const created: MemberDTO = { id: uuidOf("e", counter++), username, role: "user", disabled: false, created_at: now() };
          mock.users = [...mock.users, created].sort((left, right) => (left.username < right.username ? -1 : 1));
          mock.accounts.set(username, { id: created.id, password, role: "user" });
          return json({ id: created.id, username, role: "user" }, 201);
        });
    }

    const rootChange = /^\/api\/v1\/library-roots\/[^/]+(\/restore)?$/.exec(path);
    if (rootChange !== null && (method === "PATCH" || method === "POST")) {
      return guarded(method, path, true, () => {
        if (!headers["idempotency-key"]) return sample("errors/invalid-input-missing-idempotency-key");
        const restoring = rootChange[1] !== undefined;
        const index = mock.roots.findIndex((candidate) => candidate.id === idIn(path, "library-roots"));
        const root = mock.roots[index];
        if (root === undefined) return notFound("目录不存在。");
        const { expected_revision: expected } = body as { expected_revision: number };
        if (root.revision !== expected || root.status !== (restoring ? "disabled" : "active")) return sample("errors/revision-conflict");
        const updated: RootListItemDTO = { ...root, status: restoring ? "active" : "disabled", revision: root.revision + 1, updated_at: now(), scan_watch_mode: null };
        mock.roots = mock.roots.map((candidate, position) => (position === index ? updated : candidate));
        recordOperation({ operation: restoring ? "restore" : "disable", status: "succeeded", root_id: root.id, revision: updated.revision });
        return json({ id: root.id, path: root.name, status: updated.status, revision: updated.revision });
      });
    }

    // 受治理操作（只有管理员）：字段修正、归组、元数据问题与核对、操作记录与撤销。
    const releaseGovernance = /^\/api\/v1\/releases\/([^/]+)\/(corrections|group|issues|issue-review|claim|claim-hints|claim-preview)$/.exec(path);
    if (releaseGovernance !== null) {
      const [, releaseId = "", suffix] = releaseGovernance;
      const key = headers["idempotency-key"] ?? null;
      if (suffix === "corrections" && method === "GET") return guarded(method, path, true, () => respondToCorrections(mock.governance, releaseId));
      if (suffix === "corrections" && method === "PATCH") return guarded(method, path, true, () => respondToCorrect(mock.governance, releaseId, key, body));
      if (suffix === "group" && method === "POST") return guarded(method, path, true, () => respondToGroupChange(mock.governance, releaseId, key, body));
      if (suffix === "issues" && method === "GET") return guarded(method, path, true, () => respondToReleaseIssues(mock.governance, releaseId));
      if (suffix === "claim-hints" && method === "GET") return guarded(method, path, true, () => respondToClaimHints(mock.governance, releaseId));
      if (suffix === "claim-preview" && method === "GET") return guarded(method, path, true, () => respondToClaimPreview(mock.governance, releaseId, search));
      if (suffix === "claim" && method === "POST") return guarded(method, path, true, () => respondToClaimRelease(mock.governance, releaseId, key, body));
      if (suffix === "issue-review" && method === "POST") return guarded(method, path, true, () => respondToIssueReview(mock.governance, releaseId, key, body));
      return sample("errors/method-not-allowed");
    }
    if (key === "GET /api/v1/admin/inbox") return guarded(method, path, true, () => respondToInbox(mock.governance, mock.curation, mock.artists, search));
    if (key === "GET /api/v1/release-issues") return guarded(method, path, true, () => respondToIssues(mock.governance, search));
    if (key === "GET /api/v1/release-claims") return guarded(method, path, true, () => respondToClaims(mock.governance, search));
    const claimRead = /^\/api\/v1\/release-claims\/([^/]+)$/.exec(path);
    if (claimRead !== null && method === "GET") return guarded(method, path, true, () => respondToClaim(mock.governance, claimRead[1] ?? ""));
    if (path.startsWith(`${LAN_DEVICE_API}/`)) return guarded(method, path, true, () => lanDevices.respond(method, path, body));

    // 自动整理（管理员）。
    if (key === `GET ${PLUGINS_API}`) return guarded(method, path, true, () => plugins.list(mock.curation));
    if (key === `POST ${PLUGINS_API}/preview`) return guarded(method, path, true, () => plugins.preview(headers["content-type"], body));
    if (key === `POST ${PLUGINS_API}`) return guarded(method, path, true, () => plugins.install(mock.curation, body));
    if (key === `DELETE ${PLUGINS_API}/${demoPlugin.id}`) return guarded(method, path, true, () => plugins.delete(mock.curation));
    // 匿名统计：默认已确认说明，概览上不出现；关于在登录前也能读。
    if (key === "GET /api/v1/system/about") return json(sampleBody("insights/about"));
    if (key === "GET /api/v1/admin/insights") return guarded(method, path, true, () => json({ ...(sampleBody("insights/status") as object), notice_acknowledged: true }));
    if (key === "GET /api/v1/admin/audio-analysis/settings") return guarded(method, path, true, () => sample("audio-analysis/settings-disabled"));
    if (key === "GET /api/v1/admin/recommendations/settings") return guarded(method, path, true, () => sample("recommendations/settings-unavailable"));
    if (key === "GET /api/v1/admin/background/queues") return guarded(method, path, true, () => sample(mock.curation.settings.enabled ? "background/queues-running" : "background/queues-fresh"));
    if (key === "GET /api/v1/admin/curation/settings") return guarded(method, path, true, () => respondToCurationSettings(mock.curation));
    if (key === "PUT /api/v1/admin/curation/settings") return guarded(method, path, true, () => respondToUpdateCurationSettings(mock.curation, body));
    if (key === "GET /api/v1/admin/curation/sources") return guarded(method, path, true, () => respondToCurationSources(mock.curation));
    const curationSource = /^\/api\/v1\/admin\/curation\/sources\/([^/]+)$/.exec(path);
    if (curationSource !== null && method === "PUT") return guarded(method, path, true, () => respondToSetCurationSource(mock.curation, decodeURIComponent(curationSource[1] ?? ""), body));
    const curationSourceKey = /^\/api\/v1\/admin\/curation\/sources\/([^/]+)\/keys\/([^/]+)$/.exec(path);
    if (curationSourceKey !== null && (method === "PUT" || method === "DELETE")) {
      const sourceId = decodeURIComponent(curationSourceKey[1] ?? "");
      const keyName = decodeURIComponent(curationSourceKey[2] ?? "");
      const sent = method === "PUT" && typeof body === "object" && body !== null ? (body as { key?: unknown }).key : null;
      if (method === "PUT" && typeof sent !== "string") return guarded(method, path, true, () => failure(400, "invalid_input", "请求体无效"));
      return guarded(method, path, true, () => respondToSetCurationSourceKey(mock.curation, sourceId, keyName, method === "PUT" ? (sent as string) : null));
    }
    if (key === "GET /api/v1/admin/curation/progress") return guarded(method, path, true, () => respondToCurationProgress(mock.curation));
    // 写入文件标签：只模拟页面打开时读取的状态（没有写过、没有进行中的任务），写入流程由组件测试覆盖。
    if (key === "GET /api/v1/admin/tag-writeback/runs/latest") return guarded(method, path, true, () => sample("tag-writeback/latest-empty"));
    if (/^\/api\/v1\/admin\/tag-writeback\/releases\/[^/]+\/state$/.test(path)) return guarded(method, path, true, () => sample("tag-writeback/release-state"));
    if (key === "GET /api/v1/admin/curation/redo/preview") return guarded(method, path, true, () => respondToRedoPreview(mock.curation));
    if (key === "POST /api/v1/admin/curation/corrections/redo") return guarded(method, path, true, () => respondToRedoCorrections(mock.curation));
    if (key === "POST /api/v1/admin/curation/requery") return guarded(method, path, true, () => respondToRequeryAll(mock.curation, body));
    if (key === "POST /api/v1/admin/curation/judgements/redo") return guarded(method, path, true, () => respondToRedoJudgements(mock.curation, body));
    if (key === "POST /api/v1/admin/curation/redo-runs") return guarded(method, path, true, () => respondToStartRedoRun(mock.curation, body));
    const cancelRedo = /^\/api\/v1\/admin\/curation\/redo-runs\/([^/]+)\/cancel$/.exec(path);
    if (method === "POST" && cancelRedo !== null) return guarded(method, path, true, () => respondToCancelRedoRun(mock.curation, cancelRedo[1] ?? ""));
    if (key === "GET /api/v1/admin/curation/classifications") return guarded(method, path, true, () => respondToCurationClassifications(mock.curation));
    if (key === "GET /api/v1/admin/curation/batches") return guarded(method, path, true, () => respondToCurationBatches(mock.curation, search));
    const curationBatch = /^\/api\/v1\/admin\/curation\/batches\/([^/]+)$/.exec(path);
    if (curationBatch !== null && method === "GET") return guarded(method, path, true, () => respondToCurationBatch(mock.curation, curationBatch[1] ?? ""));
    if (key === "POST /api/v1/admin/curation/reverts") return guarded(method, path, true, () => respondToScopeRevert(mock.curation, headers["idempotency-key"] ?? null, body));
    if (key === "GET /api/v1/admin/curation/suppressions") return guarded(method, path, true, () => respondToSuppressions(mock.curation, search));
    const curationMarker = /^\/api\/v1\/admin\/curation\/suppressions\/([^/]+)$/.exec(path);
    if (curationMarker !== null && method === "DELETE") return guarded(method, path, true, () => respondToClearSuppression(mock.curation, curationMarker[1] ?? ""));
    if (key === "GET /api/v1/admin/curation/conflicts") return guarded(method, path, true, () => respondToCurationConflicts(mock.curation, search));
    if (key === "GET /api/v1/admin/curation/unmatched") return guarded(method, path, true, () => respondToCurationUnmatched(mock.curation, search));
    const releaseCuration = /^\/api\/v1\/admin\/curation\/releases\/([^/]+)\/(match-results|recheck|correction|adopt-names?|external-match(?:\/preview)?|plugin-candidates|match-dismissal)$/.exec(path);
    if (releaseCuration !== null) {
      const [, releaseId = "", action] = releaseCuration;
      if (method === "POST" && (action === "adopt-name" || action === "adopt-names")) {
        return guarded(method, path, true, () => respondToAdoptNames(mock.governance, releaseId, headers["idempotency-key"] ?? null, body, action === "adopt-names"));
      }
      if (action === "match-results" && method === "GET") return guarded(method, path, true, () => respondToMatchResults(mock.curation, releaseId));
      if (action === "plugin-candidates" && method === "GET") return guarded(method, path, true, () => respondToPluginCandidates(mock.curation, releaseId, search));
      if ((action === "external-match" || action === "external-match/preview") && method === "POST") return guarded(method, path, true, () => respondToExternalMatch(mock.curation, releaseId, body, action.endsWith("/preview")));
      if (action === "match-dismissal" && method === "POST") return guarded(method, path, true, () => respondToMatchDismissal(mock.curation, releaseId, body, "30000000-0000-4000-8000-0000000000d1"));
      if (action === "recheck" && method === "POST") return guarded(method, path, true, () => ({ status: 202, body: null }));
      if (action === "correction" && method === "POST") return guarded(method, path, true, () => respondToCorrectionRefill(mock.curation, releaseId));
    }
    if (key === "GET /api/v1/admin/curation/relaxed-matches/counts") return guarded(method, path, true, () => respondToRelaxedCounts(mock.curation));
    if (key === "GET /api/v1/admin/curation/relaxed-matches") return guarded(method, path, true, () => respondToRelaxedMatches(mock.curation, search));
    if (key === "POST /api/v1/admin/curation/relaxed-matches/revert") return guarded(method, path, true, () => respondToRelaxedRevert(mock.curation, headers["idempotency-key"] ?? null, body));
    if (key === "GET /api/v1/admin/curation/corrections/summary") return guarded(method, path, true, () => respondToCorrectionSummary(mock.curation));
    if (key === "GET /api/v1/admin/curation/corrections") return guarded(method, path, true, () => respondToModelCorrections(mock.curation, search));
    if (key === "POST /api/v1/admin/curation/corrections/revert") return guarded(method, path, true, () => respondToCorrectionRevert(mock.curation, headers["idempotency-key"] ?? null, body));
    if (key === "POST /api/v1/admin/curation/corrections/retry") return guarded(method, path, true, () => respondToCorrectionRetry(mock.curation));
    const matchSelection = /^\/api\/v1\/admin\/curation\/releases\/([^/]+)\/match-selection$/.exec(path);
    if (matchSelection !== null && method === "POST") return guarded(method, path, true, () => respondToMatchSelection(mock.curation, matchSelection[1] ?? "", body));
    const curationException = /^\/api\/v1\/admin\/curation\/exceptions\/([^/]+)\/(accept|decline)$/.exec(path);
    if (curationException !== null && method === "POST") {
      const id = curationException[1] ?? "";
      return guarded(method, path, true, () => (curationException[2] === "accept" ? respondToAcceptException(mock.curation, id) : respondToDeclineException(mock.curation, id)));
    }
    if (key === "GET /api/v1/admin/curation/conversations") return guarded(method, path, true, () => respondToCurationConversations(mock.curation, search));
    if (key === "GET /api/v1/operations/groups") return guarded(method, path, true, () => respondToOperationGroups(mock.governance, search));
    if (key === "GET /api/v1/operations") return guarded(method, path, true, () => respondToOperations(mock.governance, search));
    const operationRevert = /^\/api\/v1\/operations\/([^/]+)\/revert$/.exec(path);
    if (operationRevert !== null && method === "POST") {
      return guarded(method, path, true, () => {
        const id = operationRevert[1] ?? "";
        return respondToCurationOperationRevert(mock.curation, id) ?? respondToRevert(mock.governance, id, headers["idempotency-key"] ?? null);
      });
    }

    // 专辑级的接口：版本对比（登录即可读）与默认版本的设定（只有管理员）。
    const groupRoute = /^\/api\/v1\/release-groups\/([^/]+)\/(default|comparison)$/.exec(path);
    if (groupRoute !== null) {
      const [, groupId = "", suffix] = groupRoute;
      if (suffix === "default" && method === "POST") return guarded(method, path, true, () => respondToGroupDefault(mock.governance, groupId, headers["idempotency-key"] ?? null, body));
      if (suffix === "comparison" && method === "GET") return guarded(method, path, false, () => respondToGroupComparison(mock, groupId));
      return sample("errors/method-not-allowed");
    }

    const descriptionRoute = /^\/api\/v1\/releases\/([^/]+)\/description$/.exec(path);
    if (descriptionRoute !== null && method === "GET") {
      return guarded(method, path, true, () => {
        const [lang, ...extra] = search.getAll("lang");
        if (extra.length !== 0 || (lang !== "zh" && lang !== "en")) return failure(400, "invalid_input", "语言必须是 zh 或 en。");
        const id = descriptionRoute[1] ?? "";
        const release = releaseDetailFor(mock, id);
        if (release === undefined) return notFound("发行不存在。");
        const description = mock.descriptionsByLang.get(id)?.[lang] ?? (release.description?.lang === lang ? release.description : null);
        return json({ description });
      });
    }

    // 专辑详情：组详情与版本详情登录即可读，完整证据只有管理员能读。
    const catalogPath = /^\/api\/v1\/(release-groups|releases)\/([^/]+)(\/evidence)?$/.exec(path);
    if (catalogPath !== null && method === "GET") {
      const [, kind, id = "", evidence] = catalogPath;
      if (kind === "release-groups" && evidence !== undefined) return sample("errors/not-found-api");
      return guarded(method, path, evidence !== undefined, () => {
        if (kind === "release-groups") return respondToGroupDetail(mock, id);
        return evidence === undefined ? respondToReleaseDetail(mock, id) : respondToReleaseEvidence(mock, id);
      });
    }

    const trackAnalysis = /^\/api\/v1\/tracks\/([^/]+)\/analysis$/.exec(path);
    if (trackAnalysis !== null && method === "GET") {
      return guarded(method, path, false, () => {
        const pending = sampleBody("tracks/analysis-pending") as Record<string, unknown>;
        return json({ ...pending, track_id: trackAnalysis[1] ?? "" });
      });
    }

    const scanPath = /^\/api\/v1\/scans\/([^/]+)(\/cancel|\/diagnostics|\/report)?$/.exec(path);
    if (scanPath !== null) {
      const id = scanPath[1] ?? "";
      const suffix = scanPath[2];
      return guarded(method, path, suffix !== undefined, () => {
        const scan = mock.scans.get(id);
        if (scan === undefined) return sample("errors/not-found-scan");
        if (suffix === "/report" && method === "GET") {
          const page = Number(search.get("page") ?? "1");
          const pageSize = Number(search.get("page_size") ?? "20");
          if (!Number.isSafeInteger(page) || page < 1 || !Number.isInteger(pageSize) || pageSize < 1 || pageSize > 100) return sample("errors/invalid-pagination");
          if (scan.report_status === undefined || scan.report_status === "legacy") return sample("scan-feedback/report-legacy");
          if (scan.status === "running") return sample("scan-feedback/report-pending");
          const report = mock.scanReports.get(id);
          if (scan.report_status === "unavailable" || report === undefined) return sample("scan-feedback/report-unavailable");
          return json({ ...report, added_albums: {
            items: report.added_albums.items.slice((page - 1) * pageSize, page * pageSize),
            pagination: { page, page_size: pageSize, total: report.added_albums.items.length },
          } });
        }
        if (suffix === "/diagnostics" && method === "GET") return json(mock.diagnostics.get(id) ?? { items: [], summary: { total: 0, counts: [] } });
        if (suffix === "/cancel" && method === "POST") {
          if (scan.status !== "running") return json(scan, 200);
          const requested: ScanDTO = { ...scan, cancel_requested_at: scan.cancel_requested_at ?? now() };
          mock.scans.set(id, requested);
          return json(requested, 202);
        }
        if (suffix === undefined && method === "GET") {
          if (scan.status !== "running") return json(scanForViewer(scan));
          // 取消请求被接受后，扫描还要走完当前步骤：第一次读取仍是“取消请求中”，下一次读取它已经停下。
          if (scan.cancel_requested_at !== null) {
            const afterCancel = (cancelReads.get(id) ?? 0) + 1;
            cancelReads.set(id, afterCancel);
            return json(afterCancel === 1 ? scan : finishScan(scan, "canceled"));
          }
          const reads = (scanReads.get(id) ?? 0) + 1;
          scanReads.set(id, reads);
          if (mock.scanFinishesAfterReads !== null && reads >= mock.scanFinishesAfterReads) return json(finishScan(scan, mock.scanOutcome));
          return json(scanForViewer(scan));
        }
        return sample("errors/method-not-allowed");
      });
    }

    if (/^\/api\/v1\/users\/[^/]+\/password$/.test(path) && method === "POST") {
      // 重置成员密码：对自己 403 self_password_reset；停用的成员也能重置，仍是停用；该成员的会话全部撤销。
      return guarded(method, path, true, () => {
        const target = mock.users.find((user) => user.id === idIn(path, "users"));
        if (target === undefined) return sample("errors/not-found-user");
        if (target.username === mock.session) return sample("errors/self-password-reset");
        const { password } = body as { password: string };
        if (!/^[\x20-\x7E]{6,72}$/.test(password)) return sample("errors/invalid-input-password");
        const account = mock.accounts.get(target.username);
        if (account !== undefined) account.password = password;
        return sample("users/password-reset");
      });
    }

    const userChange = /^\/api\/v1\/users\/[^/]+(\/sessions\/revoke)?$/.exec(path);
    if (userChange !== null && (method === "PATCH" || method === "POST")) {
      return guarded(method, path, true, () => {
        const revoking = userChange[1] !== undefined;
        const index = mock.users.findIndex((user) => user.id === idIn(path, "users"));
        const target = mock.users[index];
        if (target === undefined) return sample("errors/not-found-user");
        if (revoking) {
          if (target.username === mock.session) mock.session = null;
          return json({ revoked: true });
        }
        const { disabled } = body as { disabled: boolean };
        const enabledAdmins = mock.users.filter((user) => user.role === "admin" && !user.disabled).length;
        if (disabled && !target.disabled && target.role === "admin" && enabledAdmins <= 1) return sample("errors/last-admin");
        mock.users = mock.users.map((user, position) => (position === index ? { ...user, disabled } : user));
        if (disabled && target.username === mock.session) mock.session = null;
        return json({ disabled });
      });
    }

    return sample("errors/not-found-api");
  };

  // 在浏览器上下文上拦截：同一上下文里的多个页面（例如跨标签页退出）共享同一个后端。
  await context.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    // 页面诊断的上传与现场检查的回传：单独收下（204），不混进各用例核对的 calls。
    if (request.method() === "POST" && (url.pathname === "/api/v1/diagnostics/client-events" || /^\/api\/v1\/diagnostics\/probes\/[^/]+\/result$/.test(url.pathname))) {
      if (viewer() === null) {
        const unauthorized = loadApiSample("errors/unauthorized");
        await route.fulfill({ status: unauthorized.status, contentType: "application/json", body: JSON.stringify(unauthorized.body) });
        return;
      }
      const raw = request.postData();
      let uploaded: unknown = raw;
      if (url.pathname.endsWith("client-events") && raw !== null) {
        try {
          uploaded = JSON.parse(raw) as unknown;
        } catch {
          uploaded = raw;
        }
      }
      mock.clientDiagnostics.push({ path: url.pathname, body: uploaded });
      await route.fulfill({ status: 204, body: "" });
      return;
    }
    let body: unknown;
    let invalidJSON = false;
    try {
      // Playwright 对无请求体也返回 null，必须与显式 JSON null 区分，心形 PUT/DELETE 合法地不带 body。
      const raw = request.postData();
      body = raw === null ? undefined : url.pathname === `${PLUGINS_API}/preview` ? raw : request.postDataJSON();
    } catch {
      invalidJSON = true;
      body = undefined;
    }
    mock.calls.push({ method: request.method(), path: url.pathname, search: url.search, body, idempotencyKey: request.headers()["idempotency-key"] ?? null });
    if (/^\/api\/v1\/me\/playback(?:\/|$)/.test(url.pathname)) {
      const current = viewer();
      if (current === null) {
        const unauthorized = loadApiSample("errors/unauthorized");
        await route.fulfill({ status: unauthorized.status, contentType: "application/json", body: JSON.stringify(unauthorized.body) });
      } else {
        await mock.zones.handle(route, url.pathname, request.method(), body, current);
      }
      return;
    }
    // 封面是图片，不是 JSON：未登录 401，被标记的资源 404，其余返回合成的渐变图。
    const artwork = /^\/api\/v1\/artworks\/([^/]+)$/.exec(url.pathname);
    if (artwork !== null && request.method() === "GET") {
      const resourceId = decodeURIComponent(artwork[1] ?? "");
      if (viewer() === null || mock.brokenArtworks.has(resourceId)) {
        const failed = viewer() === null ? sample("errors/unauthorized") : notFound("封面不存在。");
        if (failed !== "abort") await route.fulfill({ status: failed.status, contentType: "application/json", body: JSON.stringify(failed.body) });
        return;
      }
      const seed = [...resourceId].reduce((sum, character) => sum + character.charCodeAt(0), 0);
      await route.fulfill({ status: 200, contentType: "image/png", headers: { "Cache-Control": "private, no-cache" }, body: gradientPng(96, seed) });
      return;
    }
    // 备份下载是附件，不是 JSON：只有管理员；文件名不对是 404 backup_not_found。
    if (/^\/api\/v1\/system\/backups\/[^/]+$/.test(url.pathname) && request.method() === "GET") {
      const current = viewer();
      const file = current?.role === "admin" ? backupFileAt(mock.system, url.pathname) : null;
      if (file === null) {
        const failed = current === null ? sample("errors/unauthorized") : current.role !== "admin" ? sample("errors/forbidden") : backupNotFound();
        if (failed !== "abort") await route.fulfill({ status: failed.status, contentType: "application/json", body: JSON.stringify(failed.body) });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: "application/octet-stream",
        headers: { "Content-Disposition": `attachment; filename="${file.name}"`, "Cache-Control": "private, no-store" },
        body: Buffer.from("PGDMP"),
      });
      return;
    }
    const handled = handle(request.method(), url.pathname, request.headers(), body, url.searchParams, url.origin, invalidJSON, url);
    if (handled === "abort") {
      await route.abort("failed");
      return;
    }
    if (handled.status === 204) await route.fulfill({ status: 204 });
    else await route.fulfill({
      status: handled.status,
      ...(handled.headers === undefined ? {} : { headers: handled.headers }),
      contentType: "application/json",
      body: JSON.stringify(handled.body),
    });
  });

  return mock;
}
