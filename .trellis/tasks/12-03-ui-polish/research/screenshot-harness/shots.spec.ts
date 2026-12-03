// 界面样式对照用的截图脚本：复制到 frontend/e2e/zz-shots.spec.ts 运行，用完删掉，不提交。接口全部由 e2e 的受控后端在浏览器里应答。
import type { Page } from "@playwright/test";
import { expect, test } from "./support/fixtures";
import type { ApiMock, MockOptions } from "./support/api-mock";
import { heading } from "./support/locators";
import { sampleBody } from "../src/test/api-samples";
import { albumGroup, albumGroups, groupDetailOf, releaseVersions, seedEvidenceComparison } from "../src/test/catalog-data";
import { personalTracksOf, PERSONAL_LISTENER_ID, seedFavoriteAlbums, seedFavoriteTracks, seedPersonalTracks, seedPlaylist } from "../src/test/personal-data";
import { LONG_TITLE, longContentGroup, multiVersionGroup, seedLongContent, seedVersions, singleVersionGroup } from "./support/albums-data";
import { seedArtistsE2E } from "./support/artist-seed";
import { seedSearch } from "./support/search";
import { openQueueScene } from "./support/queue";
import { installStewardMock, seedConversation, seedPlanConversation, seedReviewedConversation } from "./support/steward";
import { seedIssues, markUncertain, seedClaim, seedAutoOperation } from "../src/test/governance-data";
import { claimDetail, suggestionOf } from "../src/test/claim-data";
import { seedMatches } from "../src/test/matches-data";
import { enableCuration, seedBatch, seedSuppression } from "../src/test/curation-data";
import { historyItem, historyPage, historyQueue } from "../src/test/history-data";
import { installZoneAudio } from "./support/zones";
import { openAddRoot } from "./support/library";
import { chooseMemberAction } from "./support/account-password";
import type { DiagnosticsPageDTO } from "../src/features/library/api/decoders";

const OUT = process.env["SHOTS_OUT"] ?? "../temp/ui-polish/shots";

type Scene = {
  name: string;
  options: MockOptions;
  /** 只截窄屏或只截宽屏。 */
  only?: "narrow" | "wide";
  reach: (page: Page, mock: ApiMock) => Promise<void>;
  /** 多截几屏（主内容滚动）。 */
  pages?: number;
};

const suites = () => albumGroup(1, { title: "Bach: Cello Suites", artist: "Pierre Fournier", year: 1961 });
const quartets = () => albumGroup(2, { title: "Beethoven: String Quartets", artist: "Alban Berg Quartett", year: 1989 });
const concertos = () => albumGroup(3, { title: "Mozart: Piano Concertos", artist: "Mitsuko Uchida", year: 1990 });
const live = () => albumGroup(4, { title: "Bach: Cello Suites (Live)", artist: "Pierre Fournier", year: 1961 });

function seedIssueScene(mock: ApiMock) {
  mock.groups = [suites(), quartets(), live()];
  seedIssues(mock.governance, suites().representative.id, {
    fields: [
      { field: "media_type", value: "CD", reason: "inconsistent_candidates", candidates: ["CD", "Vinyl"] },
      { field: "title", value: "Bach: Cello Suites", reason: "inconsistent_candidates", candidates: ["Bach: Cello Suites", "Cello Suites BWV 1007-1012"] },
    ],
    grouping: { sourceRefs: ["Fournier/Suites/01.flac", "Fournier/Suites/02.flac"], siblings: [{ releaseId: live().representative.id, groupId: live().id, title: "Bach: Cello Suites (Live)" }] },
    missing: [{ id: "00000000-0000-4000-8000-0000000000e1", title: "Suite No. 1 – Sarabande", medium: 1, position: 4, source: "Fournier/Suites/04.flac", lastSeenAt: "2026-01-02T08:30:00Z" }],
  });
  seedIssues(mock.governance, quartets().representative.id, { fields: [{ field: "title", value: "Beethoven: String Quartets", reason: "field_missing", candidates: [] }] });
  markUncertain(mock.governance, quartets().representative.id, ["title"]);
}

function seedClaimScene(mock: ApiMock) {
  mock.groups = [suites(), quartets(), concertos()];
  mock.groupDetails.set(concertos().id, groupDetailOf(concertos(), releaseVersions(concertos(), 2)));
  const reviewer = { id: "00000000-0000-4000-8000-000000000002", username: "curator" };
  seedClaim(
    mock.governance,
    claimDetail(1, {
      title: "Bach: Cello Suites (my corrections)",
      artist: "Pierre Fournier",
      edition: "1961 original",
      directory: "Fournier/Suites",
      lastSeenAt: "2026-01-20T08:00:00Z",
      album: { id: "00000000-0000-4000-8000-0000000000f7", title: "Bach: Cello Suites Collection", siblings: [{ id: "00000000-0000-4000-8000-0000000000d1", title: "Bach: Cello Suites (live)", visible: true }] },
      defaultOf: [{ id: "00000000-0000-4000-8000-0000000000f7", title: "Bach: Cello Suites Collection" }],
      reviews: [{ issue: "media_type", reviewed_at: "2026-01-05T09:30:00Z", reviewer }],
      suggestions: [suggestionOf(suites(), ["same_files", "same_directory"], 12), suggestionOf(quartets(), ["same_directory"], 0)],
    }),
    { media_type: "valid" },
  );
  seedClaim(mock.governance, claimDetail(2, { title: "Haydn: Piano Sonatas", artist: "Piano Duo", directory: "Haydn", lastSeenAt: "2026-01-10T08:00:00Z" }));
  seedClaim(mock.governance, claimDetail(3, { title: "Mozart: Serenades", artist: "Wind Ensemble", directory: "", lastSeenAt: "2025-12-01T08:00:00Z" }));
}

function seedCurationScene(mock: ApiMock) {
  const BATCH = "00000000-0000-4000-8000-0000000000b1";
  enableCuration(mock.curation);
  mock.curation.state = "running";
  mock.curation.releases = { total: 12, processed: 5, matched: 4, unmatched: 0, conflict: 1, try_later: 0, query_error: 0 };
  seedBatch(mock.curation, { id: BATCH, openedAt: "2026-01-05T00:00:00Z" });
  const [first, second] = mock.groups;
  for (const group of [first, second]) {
    if (group === undefined) continue;
    seedAutoOperation(mock.governance, {
      type: "external_link",
      releaseId: group.representative.id,
      provider: "musicbrainz",
      basis: "MusicBrainz 发行，依据条码",
      batchId: BATCH,
      changes: {
        kind: "external_link",
        source: "musicbrainz",
        method: "barcode",
        confidence: "certain",
        external: { title: group.representative.title, artist: "Sample Artist", date: "2015-03-02", country: "JP" },
        links: [{ object_type: "release", object_id: group.representative.id, external_id: "11111111-1111-4111-8111-111111111111" }],
      },
    });
  }
  seedSuppression(mock.curation, {
    id: "00000000-0000-4000-8000-0000000000d1",
    target_type: "release",
    target_id: first?.representative.id ?? "",
    subject: "label",
    value: { mode: "set", value: "Deutsche Grammophon" },
    operation_id: null,
    created_at: "2026-01-05T00:00:00Z",
  });
}

async function mockHistory(page: Page, mock: ApiMock) {
  const items = [historyItem(1), historyItem(2), historyItem(3, { present: false }), historyItem(4), historyItem(5)];
  mock.zones.register(items);
  await page.route("**/api/v1/me/plays**", async (route) => {
    const url = new URL(route.request().url());
    const plays = "/api/v1/me/plays";
    if (url.pathname === `${plays}/tracks`) await route.fulfill({ json: historyPage(items, 1, 50) });
    else if (url.pathname === `${plays}/queue`) await route.fulfill({ json: historyQueue(items) });
    else if (url.pathname === `${plays}/recent-releases`) await route.fulfill({ json: { has_history: true, items: items.filter((i) => i.present).slice(0, 8).map((i) => ({ group_id: i.group_id, release: i.release, last_track: { id: i.track_id, title: i.title }, last_played_at: i.last_played_at })) } });
    else await route.fallback();
  });
  await installZoneAudio(page);
}

const personalSeed = (mock: ApiMock) => {
  const group = albumGroup(90, { title: "个人页测试专辑", artwork: true, track_count: 4 });
  mock.groups = [group, ...albumGroups(6, (i) => ({ artwork: i % 2 === 0 }))];
  const tracks = personalTracksOf(mock.personal.catalog).slice(0, 4);
  seedPersonalTracks(mock.personal, tracks);
  return { group, tracks };
};

const routeJson = async (page: Page, pattern: string, body: unknown) => {
  await page.route(pattern, (route) => route.request().method() === "GET" ? route.fulfill({ json: body }) : route.fallback());
};

const scenes: Scene[] = [
  { name: "01-login", options: {}, reach: async (page) => { await page.goto("/"); await expect(heading(page, "登录")).toBeVisible(); } },
  { name: "02-setup", options: { setupRequired: true }, reach: async (page) => { await page.goto("/"); await expect(page.getByRole("button", { name: "创建管理员并登录" })).toBeVisible(); } },
  { name: "03-service-unavailable", options: { failSetupStatusTimes: 99 }, reach: async (page) => { await page.goto("/"); await expect(heading(page, "暂时无法使用")).toBeVisible(); } },
  {
    name: "04-overview-admin", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => {
      mock.groups = albumGroups(12, (i) => ({ artwork: i % 3 !== 0 }));
      mock.seedScan({}, true);
      mock.seedRecentPlays(8);
      mock.recentlyAdded = mock.groups.slice(0, 6).map((group) => ({ ...group, added_at: "2026-01-02T00:00:00Z" }));
      await page.goto("/");
      await expect(heading(page, "概览")).toBeVisible();
    },
  },
  { name: "05-overview-member-empty", options: { signedInAs: "listener" }, reach: async (page, mock) => { mock.groups = []; await page.route("**/api/v1/catalog/stats", (route) => route.fulfill({ json: { albums: 0, artists: 0, composers: 0, tracks: 0 } })); await page.goto("/"); await expect(heading(page, "概览")).toBeVisible(); } },
  {
    name: "06-albums", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => {
      mock.groups = albumGroups(30, (i) => ({ artwork: i % 4 !== 1, attention_count: i % 7 === 0 ? 1 : 0, release_count: i % 5 === 0 ? 3 : 1 }));
      mock.brokenArtworks.add("cover-002.png");
      await page.goto("/albums");
      await expect(page.getByText(/共 \d+ 张专辑/)).toBeVisible();
    },
  },
  { name: "07-albums-empty-admin", options: { signedInAs: "curator" }, reach: async (page, mock) => { mock.groups = []; await page.route("**/api/v1/catalog/stats", (route) => route.fulfill({ json: { albums: 0, artists: 0, composers: 0, tracks: 0 } })); await page.goto("/albums"); await expect(page.getByText(/还没有专辑/)).toBeVisible(); } },
  { name: "08-albums-no-match", options: { signedInAs: "curator" }, reach: async (page) => { await page.goto("/albums?q=nothing"); await expect(page.getByText(/没有符合条件的专辑/)).toBeVisible(); } },
  {
    name: "09-album-detail-multi", options: { signedInAs: "curator" }, pages: 3,
    reach: async (page, mock) => {
      const group = multiVersionGroup();
      mock.groups = [group];
      seedVersions(mock, group);
      seedEvidenceComparison(mock, group.representative);
      await page.goto(`/albums/${group.id}`);
      await expect(page.getByRole("navigation", { name: "发行" })).toBeVisible();
    },
  },
  {
    name: "10-album-detail-evidence", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => {
      const group = multiVersionGroup();
      mock.groups = [group];
      seedVersions(mock, group);
      seedEvidenceComparison(mock, group.representative);
      await page.goto(`/albums/${group.id}`);
      await page.locator("summary", { hasText: "取值来历" }).click();
      await page.locator("summary", { hasText: "取值来历" }).scrollIntoViewIfNeeded();
    },
  },
  {
    name: "11-album-detail-single-nocover", options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = { ...singleVersionGroup(), representative: { ...singleVersionGroup().representative, artwork: null } };
      mock.groups = [group];
      await page.goto(`/albums/${group.id}`);
      await expect(page.getByRole("img", { name: /没有封面/ })).toBeVisible();
    },
  },
  {
    name: "12-album-detail-long", options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const long = longContentGroup();
      seedLongContent(mock, long);
      mock.groups = [long];
      await page.goto(`/albums/${long.id}`);
      await expect(heading(page, LONG_TITLE)).toBeVisible();
    },
  },
  { name: "13-album-not-found", options: { signedInAs: "listener" }, reach: async (page) => { await page.goto("/albums/00000000-0000-4000-8000-0000000000aa"); await expect(heading(page, "专辑不存在")).toBeVisible(); } },
  {
    name: "14-album-more-menu", options: { signedInAs: "curator" }, only: "wide",
    reach: async (page, mock) => {
      const group = multiVersionGroup();
      mock.groups = [group];
      seedVersions(mock, group);
      await page.goto(`/albums/${group.id}`);
      await page.locator("header", { has: page.getByRole("heading", { level: 1 }) }).getByRole("button", { name: "更多操作", exact: true }).click();
      await expect(page.getByRole("menu", { name: "更多操作", exact: true })).toBeVisible();
    },
  },
  {
    name: "15-edit-release-dialog", options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      const group = singleVersionGroup();
      mock.groups = [group];
      await page.goto(`/albums/${group.id}`);
      await page.locator("header", { has: page.getByRole("heading", { level: 1 }) }).getByRole("button", { name: "更多操作", exact: true }).click();
      await page.getByRole("menuitem", { name: /编辑/ }).first().click();
      await expect(page.getByRole("dialog")).toBeVisible();
    },
  },
  {
    name: "16-artists", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => { seedArtistsE2E(mock); await page.goto("/artists"); await expect(heading(page, "艺人")).toBeVisible(); },
  },
  {
    name: "17-artist-detail", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => { const seed = seedArtistsE2E(mock); await page.goto(`/artists/${seed.artist.id}`); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); },
  },
  {
    name: "18-artist-candidates", options: { signedInAs: "curator" },
    reach: async (page, mock) => { seedArtistsE2E(mock); await page.goto("/artist-candidates"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); },
  },
  {
    name: "19-search-results", options: { signedInAs: "listener" },
    reach: async (page, mock) => { seedSearch(mock); await page.goto(`/search?q=${encodeURIComponent("爱")}`); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); },
  },
  {
    name: "20-search-suggest", options: { signedInAs: "listener" }, only: "wide",
    reach: async (page, mock) => {
      seedSearch(mock);
      await page.goto("/albums");
      const box = page.getByRole("combobox").first();
      await box.click();
      await box.fill("爱");
      await expect(page.getByRole("listbox")).toBeVisible();
    },
  },
  {
    name: "21-me-liked", options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const { tracks } = personalSeed(mock);
      seedFavoriteTracks(mock.personal, PERSONAL_LISTENER_ID, tracks);
      await page.goto("/me/liked");
      await expect(page.getByRole("table", { name: "收藏的曲目" })).toBeVisible();
    },
  },
  {
    name: "22-me-favorites", options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      personalSeed(mock);
      seedFavoriteAlbums(mock.personal, PERSONAL_LISTENER_ID, mock.groups.slice(0, 5));
      await page.goto("/me/favorites");
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    },
  },
  {
    name: "23-me-history", options: { signedInAs: "listener" },
    reach: async (page, mock) => { await mockHistory(page, mock); await page.goto("/me/history"); await expect(page.getByRole("table")).toBeVisible(); },
  },
  {
    name: "24-me-playlists", options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const { tracks } = personalSeed(mock);
      seedPlaylist(mock.personal, PERSONAL_LISTENER_ID, { id: "00000000-0000-4000-8000-000000000091", name: "通勤路上", trackIds: tracks.map((t) => t.track_id) });
      seedPlaylist(mock.personal, PERSONAL_LISTENER_ID, { id: "00000000-0000-4000-8000-000000000092", name: "周末的早晨", trackIds: tracks.slice(0, 2).map((t) => t.track_id) });
      seedPlaylist(mock.personal, PERSONAL_LISTENER_ID, { id: "00000000-0000-4000-8000-000000000093", name: "空歌单", trackIds: [] });
      await page.goto("/me/playlists");
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    },
  },
  {
    name: "25-playlist-detail", options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const { tracks } = personalSeed(mock);
      seedPlaylist(mock.personal, PERSONAL_LISTENER_ID, { id: "00000000-0000-4000-8000-000000000091", name: "通勤路上", trackIds: tracks.map((t) => t.track_id) });
      await page.goto("/me/playlists/00000000-0000-4000-8000-000000000091");
      await expect(page.getByRole("table", { name: "歌单曲目" })).toBeVisible();
    },
  },
  { name: "26-me-ratings", options: { signedInAs: "listener" }, reach: async (page) => { await page.goto("/me/ratings"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "27-me-page", options: { signedInAs: "curator" }, only: "narrow", reach: async (page) => { await page.goto("/me"); await expect(page.getByRole("heading", { level: 1, name: "我的", exact: true })).toBeVisible(); } },
  { name: "28-issues", options: { signedInAs: "curator" }, pages: 2, reach: async (page, mock) => { seedIssueScene(mock); await page.goto("/issues"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "29-claims", options: { signedInAs: "curator" }, pages: 2, reach: async (page, mock) => { seedClaimScene(mock); await page.goto("/claims"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "30-matches-conflict", options: { signedInAs: "curator" }, pages: 2, reach: async (page, mock) => { seedMatches(mock.curation, mock); await page.goto("/matches"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "31-matches-relaxed", options: { signedInAs: "curator" }, reach: async (page, mock) => { seedMatches(mock.curation, mock); await page.goto("/matches?tab=relaxed"); await expect(page.getByRole("table")).toBeVisible(); } },
  { name: "32-matches-corrections", options: { signedInAs: "curator" }, reach: async (page, mock) => { seedMatches(mock.curation, mock); await page.goto("/matches?tab=corrections"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "33-settings-account", options: { signedInAs: "curator" }, reach: async (page) => { await page.goto("/settings/account"); await expect(heading(page, "账号")).toBeVisible(); } },
  { name: "34-settings-playback", options: { signedInAs: "curator" }, pages: 2, reach: async (page) => { await page.goto("/settings/playback"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "35-settings-agent", options: { signedInAs: "curator" }, pages: 2, reach: async (page) => { await installStewardMock(page); await page.goto("/settings/agent"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "36-settings-about", options: { signedInAs: "curator" }, reach: async (page) => { await page.goto("/settings/about"); await expect(heading(page, "关于")).toBeVisible(); } },
  { name: "37-library-roots", options: { signedInAs: "curator" }, pages: 2, reach: async (page) => { await page.goto("/settings/library"); await expect(page.getByRole("button", { name: "扫描改动" })).toBeVisible(); } },
  { name: "38-library-curation", options: { signedInAs: "curator" }, pages: 2, reach: async (page, mock) => { seedCurationScene(mock); await page.goto("/settings/library?tab=curation"); await expect(page.getByRole("region", { name: "模型判断" })).toBeVisible(); } },
  { name: "39-library-sources", options: { signedInAs: "curator" }, pages: 2, reach: async (page) => { await page.goto("/settings/library?tab=sources"); await expect(page.getByRole("switch", { name: "MusicBrainz" })).toBeVisible(); } },
  { name: "40-library-records", options: { signedInAs: "curator" }, reach: async (page, mock) => { mock.seedHistory(12); await page.goto("/settings/library?tab=records"); await expect(page.getByRole("table", { name: "扫描记录" })).toBeVisible(); } },
  {
    name: "41-scan-failed", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => {
      const diagnostics = sampleBody("scans/diagnostics-multiple-kinds") as DiagnosticsPageDTO;
      const scan = mock.seedScan({ status: "failed", finished_at: "2026-01-02T00:01:00Z", diagnostics: diagnostics.summary });
      mock.diagnostics.set(scan.id, diagnostics);
      await page.goto(`/settings/library/scans/${scan.id}`);
      await expect(page.getByRole("table", { name: "诊断明细" })).toBeVisible();
    },
  },
  { name: "42-scan-running", options: { signedInAs: "curator" }, reach: async (page, mock) => { mock.scanFinishesAfterReads = null; const scan = mock.seedScan({}, true); await page.goto(`/settings/library/scans/${scan.id}`); await expect(page.getByRole("button", { name: "取消扫描" })).toBeVisible(); } },
  { name: "43-add-root-dialog", options: { signedInAs: "curator" }, reach: async (page) => { await page.goto("/settings/library"); await openAddRoot(page); } },
  { name: "44-settings-plugins", options: { signedInAs: "curator" }, reach: async (page) => { await page.goto("/settings/plugins"); await expect(page.getByRole("heading", { name: "插件", level: 1 })).toBeVisible(); } },
  { name: "45-settings-members", options: { signedInAs: "curator" }, reach: async (page) => { await page.goto("/settings/members"); await expect(page.getByRole("rowheader", { name: /^listener/ })).toBeVisible(); } },
  { name: "46-members-confirm", options: { signedInAs: "curator" }, reach: async (page) => { await page.goto("/settings/members"); await chooseMemberAction(page, "curator", "停用…"); await expect(page.getByRole("dialog")).toBeVisible(); } },
  { name: "47-settings-devices", options: { signedInAs: "curator" }, pages: 2, reach: async (page) => { await page.goto("/settings/devices"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "48-settings-network", options: { signedInAs: "curator" }, pages: 2, reach: async (page) => { await page.goto("/settings/network"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "49-settings-clients", options: { signedInAs: "curator" }, pages: 2, reach: async (page) => { await page.goto("/settings/clients"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "50-settings-operations", options: { signedInAs: "curator" }, reach: async (page) => { await page.goto("/settings/operations"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  { name: "51-settings-backups", options: { signedInAs: "curator" }, pages: 2, reach: async (page) => { await page.goto("/settings/backups"); await expect(heading(page, "备份")).toBeVisible(); } },
  { name: "52-settings-insights", options: { signedInAs: "curator" }, pages: 2, reach: async (page) => { await page.goto("/settings/insights"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); } },
  {
    name: "53-steward-page", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page) => {
      const steward = await installStewardMock(page);
      seedConversation(steward, "版本对比", "比较这张专辑的两个版本");
      seedPlanConversation(steward);
      seedReviewedConversation(steward);
      await page.goto("/steward");
      await expect(page.getByRole("heading", { level: 1 }).first()).toBeVisible();
    },
  },
  {
    name: "54-steward-dock", options: { signedInAs: "curator" }, only: "wide",
    reach: async (page) => {
      await installStewardMock(page);
      await page.goto("/");
      await expect(heading(page, "概览")).toBeVisible();
      await page.getByRole("button", { name: /小蓝|管家/ }).first().click();
      await page.waitForTimeout(600);
    },
  },
  { name: "55-not-found", options: { signedInAs: "curator" }, reach: async (page) => { await page.goto("/nowhere"); await expect(heading(page, "页面不存在")).toBeVisible(); } },
  { name: "56-forbidden", options: { signedInAs: "listener" }, reach: async (page) => { await page.goto("/settings/members"); await expect(heading(page, "需要管理员权限")).toBeVisible(); } },
  { name: "57-queue-drawer", options: { signedInAs: "listener" }, reach: async (page, mock) => { await openQueueScene(page, mock); } },
  {
    name: "58-fullscreen-player", options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      await openQueueScene(page, mock);
      await page.keyboard.press("Escape");
      const bar = page.getByRole("region", { name: "播放器", exact: true });
      await bar.getByRole("button", { name: /全屏|打开播放|封面/ }).first().click();
      await page.waitForTimeout(800);
    },
  },
  {
    name: "59-player-bar-album", options: { signedInAs: "listener" },
    reach: async (page, mock) => { await openQueueScene(page, mock); await page.keyboard.press("Escape"); await page.waitForTimeout(400); },
  },
  {
    name: "60-user-menu", options: { signedInAs: "curator" }, only: "wide",
    reach: async (page) => {
      await page.goto("/");
      await expect(heading(page, "概览")).toBeVisible();
      await page.getByRole("button", { name: /，(?:管理员|成员)$/ }).click();
      await expect(page.getByRole("menu", { name: "账号", exact: true })).toBeVisible();
    },
  },

  {
    name: "61-network", options: { signedInAs: "curator" },
    reach: async (page) => {
      await routeJson(page, "**/api/v1/admin/network/proxy", { enabled: true, scheme: "http", host: "192.168.1.2", port: 7890, username: "", password_set: false, version: 1 });
      await page.goto("/settings/network");
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    },
  },
  {
    name: "62-clients", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page) => {
      await routeJson(page, "**/api/v1/admin/subsonic", sampleBody("subsonic/admin-get"));
      await routeJson(page, "**/api/v1/me/subsonic", sampleBody("subsonic/me-ready"));
      await routeJson(page, "**/api/v1/me/subsonic/api-keys", sampleBody("subsonic/api-keys-two"));
      await page.goto("/settings/clients");
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    },
  },
  {
    name: "63-account-full", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page) => {
      await routeJson(page, "**/api/v1/me/subsonic", sampleBody("subsonic/me-ready"));
      await routeJson(page, "**/api/v1/me/subsonic/api-keys", sampleBody("subsonic/api-keys-two"));
      await routeJson(page, "**/api/v1/me/scrobbling", sampleBody("scrobbling/connected"));
      await page.goto("/settings/account");
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    },
  },
  {
    name: "64-plugins-installed", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page) => {
      await routeJson(page, "**/api/v1/admin/plugins", sampleBody("plugins/list"));
      await page.goto("/settings/plugins");
      await expect(page.getByRole("heading", { name: "插件", level: 1 })).toBeVisible();
    },
  },
  {
    name: "65-devices-on", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => {
      await routeJson(page, "**/api/v1/admin/upnp/settings", { ...(sampleBody("upnp/settings") as Record<string, unknown>), enabled: true });
      await routeJson(page, "**/api/v1/admin/upnp/devices", sampleBody("upnp/list"));
      mock.lanDevices.addSlimProtoPlayer();
      await page.goto("/settings/devices");
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    },
  },
  {
    name: "66-operations-data", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => {
      seedCurationScene(mock);
      await page.goto("/settings/operations");
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    },
  },
  {
    name: "67-ratings-data", options: { signedInAs: "listener" },
    reach: async (page) => {
      await page.route("**/api/v1/me/ratings/tracks?**", (route) => route.fulfill({ json: sampleBody("ratings/tracks") }));
      await page.route("**/api/v1/me/ratings/lookup", (route) => route.fulfill({ json: sampleBody("ratings/lookup") }));
      await page.goto("/me/ratings");
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    },
  },
  {
    name: "68-artist-candidates-many", options: { signedInAs: "curator" },
    reach: async (page, mock) => { seedArtistsE2E(mock, { merged: false }); await page.goto("/artist-candidates?tab=external"); await expect(page.getByRole("heading", { level: 1 })).toBeVisible(); },
  },
  {
    name: "69-issue-detail", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => {
      seedIssueScene(mock);
      await page.goto("/issues");
      await page.getByRole("link", { name: /Bach: Cello Suites/ }).first().click();
      await page.waitForTimeout(500);
    },
  },
  {
    name: "70-claim-detail", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => {
      seedClaimScene(mock);
      await page.goto("/claims");
      await page.getByRole("link", { name: /Bach: Cello Suites/ }).first().click();
      await page.waitForTimeout(500);
    },
  },
  {
    name: "71-match-detail", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page, mock) => {
      seedMatches(mock.curation, mock);
      await page.goto("/matches");
      await page.getByRole("link", { name: /^潮线以北/ }).first().click();
      await page.waitForTimeout(500);
    },
  },
  {
    name: "72-version-compare", options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      const group = multiVersionGroup();
      mock.groups = [group];
      seedVersions(mock, group);
      await page.goto(`/albums/${group.id}`);
      await page.getByRole("button", { name: /对比发行/ }).click();
      await page.waitForTimeout(600);
    },
  },
  {
    name: "73-release-history", options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      seedCurationScene(mock);
      const group = mock.groups[0]!;
      await page.goto(`/albums/${group.id}`);
      await page.locator("summary", { hasText: "修改记录" }).click();
      await page.locator("summary", { hasText: "修改记录" }).scrollIntoViewIfNeeded();
      await page.waitForTimeout(500);
    },
  },
  {
    name: "75-upload-tab", options: { signedInAs: "curator" },
    reach: async (page) => { await page.goto("/settings/library?tab=upload"); await page.waitForTimeout(600); },
  },

  {
    name: "76-upload-tab", options: { signedInAs: "curator" }, pages: 2,
    reach: async (page) => {
      await routeJson(page, "**/api/v1/library/uploads/targets", sampleBody("library-uploads/targets"));
      await page.route("**/api/v1/library/uploads?page=*", (route) => route.fulfill({ json: sampleBody("library-uploads/recent") }));
      await page.goto("/settings/library?tab=upload");
      await page.waitForTimeout(800);
    },
  },
];

const variants = [
  { key: "wide-light", viewport: { width: 1440, height: 900 }, colorScheme: "light" as const, narrow: false },
  { key: "wide-dark", viewport: { width: 1440, height: 900 }, colorScheme: "dark" as const, narrow: false },
  { key: "narrow-light", viewport: { width: 390, height: 844 }, colorScheme: "light" as const, narrow: true },
];

for (const variant of variants) {
  test.describe(variant.key, () => {
    test.use({ viewport: variant.viewport, colorScheme: variant.colorScheme, hasTouch: variant.narrow, isMobile: variant.narrow });
    for (const scene of scenes) {
      if (scene.only === "narrow" && !variant.narrow) continue;
      if (scene.only === "wide" && variant.narrow) continue;
      test(scene.name, async ({ page, backend }) => {
        const mock = await backend.start(scene.options);
        await scene.reach(page, mock);
        await page.evaluate(() => document.fonts.ready);
        await page.waitForTimeout(700);
        await page.screenshot({ path: `${OUT}/${variant.key}/${scene.name}.png`, animations: "disabled" });
        const pages = scene.pages ?? 1;
        for (let index = 1; index < pages; index += 1) {
          const moved = await page.evaluate(() => {
            const main = document.querySelector("main");
            let el: HTMLElement | null = main as HTMLElement | null;
            while (el !== null && !(el.scrollHeight > el.clientHeight + 4 && /auto|scroll/.test(getComputedStyle(el).overflowY))) el = el.parentElement;
            const target = el ?? (document.scrollingElement as HTMLElement);
            const before = target.scrollTop;
            target.scrollTop = before + target.clientHeight - 120;
            return target.scrollTop !== before;
          });
          if (!moved) break;
          await page.waitForTimeout(300);
          await page.screenshot({ path: `${OUT}/${variant.key}/${scene.name}-p${index + 1}.png`, animations: "disabled" });
        }
      });
    }
  });
}
