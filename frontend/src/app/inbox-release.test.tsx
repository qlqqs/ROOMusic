import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { ReleaseMatchResultDTO, UnresolvedDTO } from "../features/curation/api/decoders";
import type { FieldIssueDTO } from "../features/governance/api/decoders";
import { formatDateTime, formatUpcomingTime } from "../shared/lib/time";
import { albumGroup } from "../test/catalog-data";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { installGovernanceApi } from "../test/fake-governance";
import { installCurationApi } from "../test/fake-curation";
import { installInboxApi } from "../test/fake-inbox";
import { inboxItemPath, setupInbox } from "../test/inbox-setup";
import { failedLookup, inboxPlugin, inboxPluginBareCandidate, inboxPluginCandidate, matchResultsFixture, seedInboxSources, seedRemovedInboxSources } from "../test/matches-data";
import { enableCuration, respondToMatchSelection, unmatchedResult } from "../test/curation-data";
import { markUncertain, releaseIssuesOf, respondToIssueReview, respondToReleaseIssues, scanIssues, seedAutoOperation, seedIssues, type GovernanceData } from "../test/governance-data";
import { jsonResponse, sampleResponse } from "../test/http";
import { albumAdminActions, chooseAlbumAction } from "../test/album-actions";
import { renderApp } from "../test/render-app";

// 三张专辑：A 有字段、归组冲突与缺失曲目，B 只有拿不准的标题，C 没有问题。
const albumA = () => albumGroup(1, { title: "Alpha Suites", artist: "Alpha Cellist", year: 1998 });
const albumB = () => albumGroup(2, { title: "Beta Quartets", artist: "Beta Quartet", year: 1990 });
const albumC = () => albumGroup(3, { title: "Gamma Sonatas", artist: "Gamma Duo", year: 2005 });
const releaseOf = (group: ReturnType<typeof albumA>) => group.representative.id;

function seed(governance: GovernanceData) {
  seedIssues(governance, releaseOf(albumA()), {
    fields: [{ field: "media_type", value: "CD", reason: "inconsistent_candidates", candidates: ["CD", "Vinyl"] }],
    grouping: { sourceRefs: ["alpha/01.flac", "alpha/02.flac"], siblings: [{ releaseId: releaseOf(albumC()), groupId: albumC().id, title: "Gamma Sonatas" }] },
    missing: [{ id: "00000000-0000-4000-8000-0000000000e1", title: "Sarabande", medium: 1, position: 4, source: "alpha/04.flac", lastSeenAt: "2026-01-02T08:30:00Z" }],
  });
  seedIssues(governance, releaseOf(albumB()), { fields: [{ field: "title", value: "Beta Quartets", reason: "inconsistent_candidates", candidates: ["Beta Quartets", "Beta Quartet No. 1"] }] });
}

function setup(options: { role?: "admin" | "user" } = {}) {
  const api = installFakeApi();
  const session = installFakeSession(api, { current: options.role === "user" ? "listener" : "curator" });
  installOverviewApi(api);
  const catalog = installCatalogApi(api, { groups: [albumA(), albumB(), albumC()] });
  const governance = installGovernanceApi(api, catalog);
  const curation = installCurationApi(api, governance);
  installInboxApi(api, governance, curation, null, session);
  seed(governance);
  return { api, catalog, curation, governance };
}

const heading = (name: string, level = 1) => screen.findByRole("heading", { level, name });
const issueList = () => screen.getByRole("heading", { level: 2, name: "待处理的事项" }).closest("section") as HTMLElement;


describe("待处理：发行详情", () => {
  it("缺失曲目按各自碟号显示曲号未知或实际曲号", async () => {
    const { governance } = setup();
    const releaseId = releaseOf(albumA());
    seedIssues(governance, releaseId, {
      missing: [
        { id: "00000000-0000-4000-8000-0000000000e1", title: "Sarabande", medium: 1, position: 4, source: "alpha/04.flac", lastSeenAt: "2026-01-02T08:30:00Z" },
        { id: "00000000-0000-4000-8000-0000000000e2", title: "Prelude", medium: 2, position: 0, source: "alpha/prelude.flac", lastSeenAt: "2026-01-02T08:30:00Z" },
      ],
    });
    renderApp({ path: `/inbox?item=release%3A${releaseId}` });

    const missing = within(await screen.findByRole("table", { name: "缺失的曲目" }));
    const known = within(missing.getByRole("row", { name: /^Sarabande / }));
    const unknown = within(missing.getByRole("row", { name: /^Prelude / }));
    expect(known.getByRole("cell", { name: "第 1 张 · 第 4 首" })).toBeTruthy();
    expect(unknown.getByRole("cell", { name: "第 2 张 · 曲号未知" })).toBeTruthy();
    expect(unknown.queryByRole("cell", { name: /第 \d+ 首/ })).toBeNull();
  });

  it("选中的版本写进地址并带 aria-current；详情逐条列出字段、归组冲突（文件与同一目录的其他版本）与缺失曲目", async () => {
    setup();
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/inbox" });
    await user.click(await screen.findByRole("link", { name: /Alpha Suites/ }));
    await waitFor(() => expect(history.location.search).toBe(`?item=release%3A${releaseOf(albumA())}`));
    expect(within(issueList()).getByRole("link", { name: /Alpha Suites/ }).getAttribute("aria-current")).toBe("page");
    expect(within(issueList()).getByRole("link", { name: /Beta Quartets/ }).getAttribute("aria-current")).toBeNull();

    const detail = (await heading("Alpha Suites", 2)).closest("article") as HTMLElement;

    expect(within(detail).getByRole("link", { name: "打开此专辑" }).getAttribute("href")).toBe(`/albums/${albumA().id}?release=${releaseOf(albumA())}`);

    const fields = within(detail).getByRole("region", { name: "需要核对的字段 1" });
    const media = within(within(fields).getByText("介质类型").closest("li") as HTMLElement);
    expect(media.getByText("介质类型")).toBeTruthy();
    expect(media.getByText("候选值互相不一致")).toBeTruthy();
    const values = within(media.getByRole("list", { name: "各曲目的值" }));
    expect(values.getAllByRole("listitem").map((value) => value.textContent)).toEqual(["CD", "Vinyl"]);

    const grouping = within(detail).getByRole("heading", { level: 3, name: "同一目录的归组冲突" }).closest("section") as HTMLElement;
    expect(within(grouping).getByText("alpha/01.flac")).toBeTruthy();
    expect(within(grouping).getByRole("link", { name: "Gamma Sonatas" }).getAttribute("href")).toBe(`/albums/${albumC().id}?release=${releaseOf(albumC())}`);

    const missing = within(detail).getByRole("table", { name: "缺失的曲目" });
    const [, sarabande] = within(missing).getAllByRole("row");
    expect(within(sarabande as HTMLElement).getByRole("rowheader").textContent).toBe("Sarabande");
    expect(within(sarabande as HTMLElement).getByText("第 1 张 · 第 4 首")).toBeTruthy();
    expect(within(sarabande as HTMLElement).getByText("alpha/04.flac")).toBeTruthy();
    expect(within(sarabande as HTMLElement).getByText(/^2026-01-02 /)).toBeTruthy();
    expect(within(detail).getByRole("heading", { level: 3, name: "缺失的曲目 1 首" })).toBeTruthy();
  });

  it("拿不准的标题等字段写明在“编辑发行信息”里处理；版本不可见时就地说明", async () => {
    const { catalog } = setup();
    renderApp({ path: `/inbox?item=release%3A${releaseOf(albumB())}` });
    const detail = (await heading("Beta Quartets", 2)).closest("article") as HTMLElement;
    expect(within(detail).getByRole("button", { name: "编辑发行信息" })).toBeTruthy();
    expect(within(detail).getByRole("button", { name: "在编辑发行信息中处理标题" })).toBeTruthy();
    expect(within(detail).queryByRole("heading", { level: 3, name: "同一目录的归组冲突" })).toBeNull();

    catalog.hiddenReleases.add(releaseOf(albumA()));
    renderApp({ path: `/inbox?item=release%3A${releaseOf(albumA())}` });
    expect(await screen.findByText("此发行已不存在，可能已重新扫描。")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
  });

});
const reviewPath = (releaseId: string) => `/api/v1/releases/${releaseId}/issue-review`;
const detailOf = async (title: string) => (await heading(title, 2)).closest("article") as HTMLElement;
const sectionOf = (detail: HTMLElement, name: string) => within(detail).getByRole("heading", { level: 3, name }).closest("section") as HTMLElement;

describe("待处理：核对字段与问题", () => {
  it("页面打开之后扫描改了问题（409 issue_changed）：说明“刚刚变了”，详情重新读取，按新的情况可以再核对", async () => {
    const { api, governance } = setup();
    const user = userEvent.setup();
    renderApp({ path: `/inbox?item=release%3A${releaseOf(albumA())}` });
    const detail = await detailOf("Alpha Suites");
    // 页面打开之后的一次扫描：涉及的文件变了。
    scanIssues(governance, releaseOf(albumA()), {
      ...governance.issues.get(releaseOf(albumA()))?.seed,
      grouping: { sourceRefs: ["alpha/01.flac", "alpha/02.flac", "alpha/03.flac"] },
    });
    await user.click(within(sectionOf(detail, "同一目录的归组冲突")).getByRole("button", { name: "确实是几个发行：归组冲突" }));
    expect(await screen.findByText("此问题已发生变化")).toBeTruthy();
    expect(screen.getByText("扫描改变了此问题，已重新加载，请查看后再核对。")).toBeTruthy();
    await waitFor(() => expect(within(sectionOf(screen.getByRole("article"), "同一目录的归组冲突")).getByText("alpha/03.flac")).toBeTruthy());
    expect(governance.operations).toHaveLength(0);
    await user.click(within(sectionOf(screen.getByRole("article"), "同一目录的归组冲突")).getByRole("button", { name: "确实是几个发行：归组冲突" }));
    expect(await screen.findByText(/已将“归组冲突”标记为已核对/)).toBeTruthy();
    const bases = api.requestsTo("POST", reviewPath(releaseOf(albumA()))).map((request) => (request.body as { basis: string }).basis);
    expect(bases).toHaveLength(2);
    expect(bases[0]).not.toBe(bases[1]);
  });

  it("结果不确定：提示“结果未确认”，“重试”沿用同一个幂等键，不会重复核对", async () => {
    const { api, governance } = setup();
    const user = userEvent.setup();
    renderApp({ path: `/inbox?item=release%3A${releaseOf(albumA())}` });
    const detail = await detailOf("Alpha Suites");
    api.on("POST", /^\/api\/v1\/releases\/[^/]+\/issue-review$/, () => {
      throw new Error("connection reset");
    });
    await user.click(within(sectionOf(detail, "同一目录的归组冲突")).getByRole("button", { name: "确实是几个发行：归组冲突" }));
    expect(await screen.findByText("无法确认结果")).toBeTruthy();
    api.on("POST", /^\/api\/v1\/releases\/[^/]+\/issue-review$/, (request) => {
      const result = respondToIssueReview(governance, releaseOf(albumA()), request.headers.get("Idempotency-Key"), request.body);
      return jsonResponse(result.status, result.body);
    });
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByText(/已将“归组冲突”标记为已核对/)).toBeTruthy();
    const requests = api.requestsTo("POST", reviewPath(releaseOf(albumA())));
    expect(requests).toHaveLength(2);
    expect(requests[1]?.headers.get("Idempotency-Key")).toBe(requests[0]?.headers.get("Idempotency-Key"));
    expect(governance.operations).toHaveLength(1);
  });

  it("来源与介质类型在字段行里核对；其余字段由“编辑发行信息”处理，确认扫描值之后字段不再列出", async () => {
    const { governance } = setup();
    const user = userEvent.setup();
    markUncertain(governance, releaseOf(albumB()), ["title"]);
    const { history } = renderApp({ path: `/inbox?item=release%3A${releaseOf(albumA())}` });
    const fields = sectionOf(await detailOf("Alpha Suites"), "需要核对的字段 1");
    await user.click(within(fields).getByRole("button", { name: "确认是 CD：介质类型" }));
    expect(await screen.findByText(/已将“介质类型”标记为已核对/)).toBeTruthy();
    // “编辑发行信息”一直在页头；可以核对的字段也有铅笔，值不对时直接改。
    expect(within(await detailOf("Alpha Suites")).getByRole("button", { name: "编辑发行信息" })).toBeTruthy();
    expect(within(sectionOf(await detailOf("Alpha Suites"), "需要核对的字段 1")).getByRole("button", { name: "在编辑发行信息中处理介质类型" })).toBeTruthy();

    await user.click(within(issueList()).getByRole("link", { name: /Beta Quartets/ }));
    await user.click(within(sectionOf(await detailOf("Beta Quartets"), "需要核对的字段 1")).getByRole("button", { name: "在编辑发行信息中处理标题" }));
    const dialog = await screen.findByRole("dialog", { name: /编辑发行信息/ });
    const title = await within(dialog).findByRole("group", { name: "标题" });
    expect(title.hasAttribute("data-focused")).toBe(true);
    expect(within(title).getByText("扫描结果不确定")).toBeTruthy();
    expect(within(title).getByText("无法确定：候选值互相不一致")).toBeTruthy();
    expect(document.activeElement).toBe(within(title).getByRole("radio", { checked: true }));
    await user.click(within(title).getByRole("button", { name: "确认扫描值" }));
    await user.click(within(dialog).getByRole("button", { name: "保存修改" }));
    expect(await screen.findByText(/已保存修改：标题/)).toBeTruthy();
    expect(await screen.findByText("这一项处理完了")).toBeTruthy();
    const done = await within(issueList()).findByRole("link", { name: /Beta Quartets，.*，已处理$/, current: "page" });
    expect(done.querySelector("[data-done]")).toBeTruthy();
    expect(within(issueList()).getByRole("link", { name: /Alpha Suites/ }).compareDocumentPosition(done) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(history.location.search).toBe(`?item=release%3A${releaseOf(albumB())}`);
    expect(await detailOf("Beta Quartets")).toBeTruthy();

    const completion = screen.getByText("这一项处理完了").closest("p");
    if (completion === null) throw new Error("缺少详情处理状态");
    const next = within(completion).getByRole("button", { name: "下一项" });
    expect(next.hasAttribute("aria-keyshortcuts")).toBe(false);
    await user.click(next);
    expect(await detailOf("Alpha Suites")).toBeTruthy();
    expect(history.location.search).toBe(`?item=release%3A${releaseOf(albumA())}`);
  });

  it("字段条目写明种类与所在曲目，用条目自己的核对键核对", async () => {
    const { api, governance } = setup();
    const releaseId = releaseOf(albumA());
    const detail = respondToReleaseIssues(governance, releaseId).body as { fields: Record<string, unknown>[] } & Record<string, unknown>;
    const trackId = "00000000-0000-4000-8000-0000000000f1";
    const rejected = {
      kind: "model_rejected",
      track_id: trackId,
      track_title: "Prelude",
      disc: 1,
      position: 2,
      issue: `model_rejected:${trackId}:title`,
      field: "title",
      value: "Prelude",
      reason_code: null,
      candidates: [],
      candidate_track_counts: null,
      reviewable: true,
      basis: "a".repeat(64),
      status: "open",
      review: null,
    };
    api.on("GET", new RegExp(`^/api/v1/releases/${releaseId}/issues$`), () => jsonResponse(200, { ...detail, fields: [rejected] }));
    api.on("POST", reviewPath(releaseId), () => jsonResponse(503, { error: { code: "database_unavailable", message: "x" } }));
    const user = userEvent.setup();
    renderApp({ path: `/inbox?item=release%3A${releaseId}` });
    const fields = sectionOf(await detailOf("Alpha Suites"), "需要核对的字段 1");
    expect(within(fields).getByText("第 1 张第 2 首《Prelude》 · 标题")).toBeTruthy();
    expect(within(fields).getByText("模型修正未通过核对")).toBeTruthy();
    await user.click(within(fields).getByRole("button", { name: "确认是 Prelude：曲目的标题（模型修正未通过核对）" }));
    await waitFor(() => expect(api.requestsTo("POST", reviewPath(releaseId))).toHaveLength(1));
    const [request] = api.requestsTo("POST", reviewPath(releaseId));
    expect(request?.body).toEqual({ expected_revision: 1, issue: `model_rejected:${trackId}:title`, action: "review", basis: "a".repeat(64) });
  });

  it("待核实的模型修正写明种类与原先没核对上的原因，确认时用待核实的核对键", async () => {
    const { api, governance } = setup();
    const releaseId = releaseOf(albumA());
    const detail = respondToReleaseIssues(governance, releaseId).body as { fields: Record<string, unknown>[] } & Record<string, unknown>;
    const unverified = {
      kind: "model_unverified",
      track_id: null,
      track_title: null,
      disc: null,
      position: null,
      issue: "model_unverified:media_type",
      field: "media_type",
      value: "CD+DVD",
      reason_code: "invalid_value",
      candidates: ["CD+DVD"],
      candidate_track_counts: null,
      reviewable: true,
      basis: "b".repeat(64),
      status: "open",
      review: null,
    };
    api.on("GET", new RegExp(`^/api/v1/releases/${releaseId}/issues$`), () => jsonResponse(200, { ...detail, fields: [unverified] }));
    api.on("POST", reviewPath(releaseId), () => jsonResponse(503, { error: { code: "database_unavailable", message: "x" } }));
    const user = userEvent.setup();
    renderApp({ path: `/inbox?item=release%3A${releaseId}` });
    const fields = sectionOf(await detailOf("Alpha Suites"), "需要核对的字段 1");
    expect(within(fields).getByText("模型修正待核实")).toBeTruthy();
    expect(within(fields).getByText("不在可识别的取值里")).toBeTruthy();
    await user.click(within(fields).getByRole("button", { name: "确认是 CD+DVD：介质类型（模型修正待核实）" }));
    await waitFor(() => expect(api.requestsTo("POST", reviewPath(releaseId))).toHaveLength(1));
    const [request] = api.requestsTo("POST", reviewPath(releaseId));
    expect(request?.body).toEqual({ expected_revision: 1, issue: "model_unverified:media_type", action: "review", basis: "b".repeat(64) });
  });

  it("曲目字段的铅笔打开这首曲目的“修正曲目信息”，定位到这个字段并写出原因", async () => {
    const { api, governance } = setup();
    const releaseId = releaseOf(albumA());
    const detail = respondToReleaseIssues(governance, releaseId).body as { fields: Record<string, unknown>[] } & Record<string, unknown>;
    const trackId = "00000000-0000-4000-8000-0000000000f2";
    const artist = {
      kind: "uncertain",
      track_id: trackId,
      track_title: "Prelude",
      disc: 1,
      position: 2,
      issue: `uncertain:${trackId}:artist`,
      field: "artist",
      value: "Alpha Ensemble",
      reason_code: "values_disagree",
      candidates: ["Alpha Ensemble", "Alpha Ens."],
      candidate_track_counts: null,
      reviewable: false,
      basis: null,
      status: "open",
      review: null,
    };
    api.on("GET", new RegExp(`^/api/v1/releases/${releaseId}/issues$`), () => jsonResponse(200, { ...detail, fields: [artist] }));
    api.on("GET", new RegExp(`^/api/v1/tracks/${trackId}/corrections$`), () => sampleResponse("tracks/corrections-get"));
    const user = userEvent.setup();
    renderApp({ path: `/inbox?item=release%3A${releaseId}` });
    const fields = sectionOf(await detailOf("Alpha Suites"), "需要核对的字段 1");
    await user.click(within(fields).getByRole("button", { name: "在修正曲目信息中修改《Prelude》的曲目艺人" }));
    const dialog = await screen.findByRole("dialog", { name: "修正曲目信息：Prelude" });
    const group = await within(dialog).findByRole("group", { name: /曲目艺人/ });
    expect(group.hasAttribute("data-focused")).toBe(true);
    expect(within(group).getByText(/^无法确定：/)).toBeTruthy();
    expect(document.activeElement).toBe(within(group).getByRole("radio", { checked: true }));
    expect(within(dialog).queryAllByRole("group").filter((item) => item.hasAttribute("data-focused"))).toHaveLength(1);
  });

  it("核对当前筛选的最后一项后仍保留已处理行，没有下一项", async () => {
    setup();
    const user = userEvent.setup();
    const { history } = renderApp({ path: `/inbox?category=grouping&item=release%3A${releaseOf(albumA())}` });
    await within(await screen.findByRole("region", { name: "待处理的事项" })).findByRole("link", { name: /^Alpha Suites/ });
    const grouping = within(sectionOf(await detailOf("Alpha Suites"), "同一目录的归组冲突"));
    await user.click(grouping.getByRole("button", { name: "确实是几个发行：归组冲突" }));
    await screen.findByText("已将“归组冲突”标记为已核对");
    expect(screen.queryByRole("button", { name: "下一项" })).toBeNull();
    expect(history.location.search).toBe(`?category=grouping&item=release%3A${releaseOf(albumA())}`);
    expect(await within(issueList()).findByRole("link", { name: /^Alpha Suites.*已处理$/, current: "page" })).toBeTruthy();
  });
});
describe("专辑详情的“查看问题”", () => {
  it("当前版本需要关注时管理员有“查看问题”，打开问题页并选中这个版本；没有问题的版本没有", async () => {
    setup();
    const user = userEvent.setup();
    const { history } = renderApp({ path: `/albums/${albumA().id}` });
    await chooseAlbumAction(user, "查看问题");
    await waitFor(() => expect(history.location.pathname).toBe("/inbox"));
    expect(history.location.search).toBe(`?item=release%3A${releaseOf(albumA())}`);
    expect(await heading("Alpha Suites", 2)).toBeTruthy();

    renderApp({ path: `/albums/${albumC().id}` });
    await screen.findByRole("heading", { level: 1, name: "Gamma Sonatas" });
    expect(await albumAdminActions(user)).not.toContain("查看问题");
  });
});

describe("待处理：外部来源", () => {
  function sourcesSetup(unmatched = true) {
    const context = setupInbox();
    if (context.matches === null) throw new Error("缺少外部匹配夹具");
    const releaseId = context.matches.first.release_id;
    if (unmatched) seedInboxSources(context.curation, releaseId);
    const user = userEvent.setup();
    renderApp({ path: inboxItemPath(`release:${releaseId}`, { category: "source" }) });
    return { ...context, matches: context.matches, releaseId, user, base: `/api/v1/admin/curation/releases/${releaseId}` };
  }

  const sources = () => screen.findByRole("region", { name: /^外部来源/ });

  it("同一发行多个来源只占一行，来源依次列出，停用来源没有操作", async () => {
    sourcesSetup();
    const table = within(await sources());
    const rows = table.getAllByRole("listitem");
    expect(rows.map((entry) => entry.querySelector("b")?.textContent)).toEqual(["MusicBrainz", "合成唱片档案插件", "停用唱片档案插件"]);
    const off = rows[2];
    if (off === undefined) throw new Error("缺少停用来源");
    expect(off.hasAttribute("data-off")).toBe(true);
    expect(within(off).queryByRole("button")).toBeNull();
    expect(within(issueList()).getAllByRole("link", { name: /^潮线以北/ })).toHaveLength(1);
  });

  it("查过的来源写明怎么查的；不认识的查法不写", async () => {
    const { curation, matches } = setupInbox();
    if (matches === null) throw new Error("缺少专辑夹具");
    const releaseId = matches.first.release_id;
    curation.matchResults.set(releaseId, matchResultsFixture([
      unmatchedResult("musicbrainz"),
      { ...unmatchedResult("plugin:by-id"), source_name: "按编号", route: "file_id" },
      { ...unmatchedResult("plugin:future"), source_name: "以后的查法", route: "other" },
    ]));
    renderApp({ path: inboxItemPath(`release:${releaseId}`) });
    const table = within(await sources());
    const rowText = (name: string) => table.getByText(name).closest("li")?.textContent;
    expect(rowText("MusicBrainz")).toContain("按名字搜索");
    expect(rowText("按编号")).toContain("按文件编号");
    expect(rowText("以后的查法")).not.toMatch(/按名字搜索|按文件编号/);
  });

  it("灰显已删除插件，自动对应可撤销，未认出的已删除来源不显示状态标签", async () => {
    const { api, curation, governance, matches } = setupInbox();
    if (matches === null) throw new Error("缺少专辑夹具");
    const releaseId = matches.first.release_id;
    const { matched, unmatched, operationId } = seedRemovedInboxSources(curation, releaseId);
    seedIssues(governance, releaseId, {
      unidentified: { mode: "no_match", method: "search", basis: "a".repeat(64), status: "open", review: null },
    });
    renderApp({ path: inboxItemPath(`release:${releaseId}`) });
    const table = within(await sources());
    const matchedRow = table.getByText(matched.name).closest("li");
    const unmatchedRow = table.getByText(unmatched.name).closest("li");
    if (matchedRow === null || unmatchedRow === null) throw new Error("缺少已删除来源行");
    for (const row of [matchedRow, unmatchedRow]) {
      expect(row.hasAttribute("data-off")).toBe(true);
      expect(within(row).getByText("插件已删除")).toBeTruthy();
    }
    expect(within(unmatchedRow).queryByRole("button")).toBeNull();
    const header = (await screen.findByRole("article", { name: matches.first.title })).querySelector("header");
    if (header === null) throw new Error("缺少发行详情标题栏");
    expect(within(header).getByText(matched.name).textContent).toContain("已认出");
    expect(within(header).queryByText(unmatched.name)).toBeNull();

    await userEvent.click(within(matchedRow).getByRole("button", { name: `撤销对应：${matched.name}` }));
    expect(await screen.findByText("已撤销对应。")).toBeTruthy();
    const [revert] = api.requestsTo("POST", `/api/v1/operations/${operationId}/revert`);
    expect(revert?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
    await waitFor(() => expect(table.queryByText(matched.name)).toBeNull());
  });

  it("MusicBrainz 发行地址先预览，确认后带来源和外部编号写入", async () => {
    const { api, user, base, matches } = sourcesSetup();
    const table = within(await sources());
    const input = table.getByRole("textbox", { name: "MusicBrainz 发行编号或地址" });
    const externalId = matches.matching.external_id;
    await user.type(input, `https://musicbrainz.org/release-group/${externalId}`);
    await user.click(table.getByRole("button", { name: "预览此发行" }));
    expect(table.getByText(/需要发行/)).toBeTruthy();
    expect(api.requestsTo("POST", `${base}/external-match/preview`)).toHaveLength(0);
    await user.clear(input);
    await user.type(input, `https://musicbrainz.org/release/${externalId}`);
    await user.click(table.getByRole("button", { name: "预览此发行" }));
    expect(await table.findByText(/潮线以北（外部版本）/)).toBeTruthy();
    const contract = { entity: "release", source: "musicbrainz", external_id: externalId };
    expect(api.requestsTo("POST", `${base}/external-match/preview`)[0]?.body).toEqual(contract);
    expect(api.requestsTo("POST", `${base}/external-match`)).toHaveLength(0);
    await user.click(table.getByRole("button", { name: "就是这张" }));
    expect(await screen.findByText(/已对应到 MusicBrainz/)).toBeTruthy();
    const [write] = api.requestsTo("POST", `${base}/external-match`);
    expect(write?.body).toEqual(contract);
    expect(write?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
  });

  it("冲突候选按快照选定，处理过的行可前往下一项", async () => {
    const { api, user, base, matches } = sourcesSetup(false);
    const candidate = within(await sources()).getByText("纸屿 · 2000 · JP · 10 首").closest("li");
    if (candidate === null) throw new Error("缺少冲突候选");
    await user.click(within(candidate).getByRole("button", { name: "选这个：潮线以北" }));
    expect(await screen.findByText("已选定这个版本，字段会按它补齐。")).toBeTruthy();
    const [write] = api.requestsTo("POST", `${base}/match-selection`);
    expect(write?.body).toEqual({ source: "musicbrainz", snapshot_id: matches.first.result.snapshot_id, external_id: matches.matching.external_id });
    expect(await within(issueList()).findByRole("link", { name: /^潮线以北.*已处理$/ })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "下一项" }));
    expect(await screen.findByRole("heading", { name: "离岸列车" })).toBeTruthy();
  });

  it("冲突快照检查失败后保留候选，同一选择重试继续用原幂等键", async () => {
    const { api, curation, user, base, releaseId } = sourcesSetup(false);
    const path = `${base}/match-selection`;
    let refused = false;
    api.on("POST", path, ({ body }) => {
      if (!refused) {
        refused = true;
        return jsonResponse(409, { error: { code: "item_stale", message: "候选已更改" }, request_id: "stale-selection" });
      }
      const result = respondToMatchSelection(curation, releaseId, body);
      return jsonResponse(result.status, result.body);
    });
    const candidate = within(await sources()).getByText("纸屿 · 2000 · JP · 10 首").closest("li");
    if (candidate === null) throw new Error("缺少冲突候选");
    const choose = within(candidate).getByRole("button", { name: "选这个：潮线以北" });
    await user.click(choose);
    expect(await screen.findByText("候选已更改，请刷新页面后重新确认。")).toBeTruthy();
    await user.click(choose);
    expect(await screen.findByText("已选定这个版本，字段会按它补齐。")).toBeTruthy();
    const [first, second] = api.requestsTo("POST", path);
    expect(second?.headers.get("Idempotency-Key")).toBe(first?.headers.get("Idempotency-Key"));
  });

  it("按插件查找候选、选定并撤销对应，来源筛选随操作更新", async () => {
    const { api, user, base } = sourcesSetup();
    const table = within(await sources());
    expect(api.requestsTo("GET", `${base}/plugin-candidates`)).toHaveLength(0);
    await user.click(table.getByRole("button", { name: "找候选" }));
    const pick = await table.findByRole("button", { name: `就是这张：${inboxPluginCandidate.title}` });
    // 没有碟数的候选照常列出；曲数缺的只列名字，不显示曲数。
    expect(pick.closest("li")?.textContent).toContain("10 首");
    const bare = table.getByRole("button", { name: `就是这张：${inboxPluginBareCandidate.title}` }).closest("li");
    expect(bare?.textContent).not.toContain("首");
    const [read] = api.requestsTo("GET", `${base}/plugin-candidates`);
    expect(new URL(read?.path ?? "", "http://localhost").searchParams.get("source")).toBe(inboxPlugin.id);
    await user.click(pick);
    await waitFor(() => expect(api.requestsTo("POST", `${base}/external-match`)[0]?.body).toEqual({ entity: "release", source: inboxPlugin.id, external_id: inboxPluginCandidate.external_id }));
    expect(await screen.findByText(/已对应到 合成唱片档案/)).toBeTruthy();
    expect(await within(issueList()).findByRole("link", { name: /^潮线以北.*已处理$/ })).toBeTruthy();
    await user.click(await screen.findByRole("button", { name: `撤销对应：${inboxPlugin.name}` }));
    expect(await screen.findByText("已撤销对应。")).toBeTruthy();
    expect(await within(issueList()).findByRole("link", { name: /^潮线以北.*外部来源都没认出$/ })).toBeTruthy();
  });

  it("一次忽略所有来源，已处理显示是你处理的，撤销后整个对象回到待处理", async () => {
    const { api, user, base } = sourcesSetup();
    const table = within(await sources());
    await user.click(table.getByRole("button", { name: "确认都不匹配…" }));
    const confirm = table.getByRole("button", { name: "确认都不匹配" });
    await user.click(confirm);
    expect(table.getByText("请填写不匹配的原因。")).toBeTruthy();
    expect(api.requestsTo("POST", `${base}/match-dismissal`)).toHaveLength(0);
    await user.type(table.getByRole("textbox", { name: "不匹配的原因" }), "本地是自制合集");
    await user.click(confirm);
    expect(await screen.findByText(/已确认外部来源里没有这张专辑/)).toBeTruthy();
    expect(api.requestsTo("POST", `${base}/match-dismissal`)[0]?.body).toEqual({ scope: "release", reason: "本地是自制合集" });
    await user.click(screen.getByRole("link", { name: "已处理" }));
    await user.click(await screen.findByRole("link", { name: /^潮线以北.*已忽略（你）/ }));
    const ignored = within(await sources());
    expect(ignored.getAllByText("已确认不匹配")).toHaveLength(2);
    await user.click(ignored.getByRole("button", { name: "撤销确认不匹配：MusicBrainz" }));
    expect(await screen.findByText("已撤销对应。")).toBeTruthy();
    await user.click(screen.getByRole("link", { name: /^待处理，/ }));
    expect(await within(issueList()).findByRole("link", { name: /^潮线以北.*外部来源都没认出$/ })).toBeTruthy();
  });

  /** MusicBrainz 还没有结论的一张专辑：没有别的来源，打开“外部来源”这一项。 */
  function unresolvedSetup(unresolved: UnresolvedDTO | null, results: ReleaseMatchResultDTO[] = []) {
    const context = setupInbox();
    if (context.matches === null) throw new Error("缺少外部匹配夹具");
    const releaseId = context.matches.first.release_id;
    context.curation.matchResults.set(releaseId, matchResultsFixture(results, true, unresolved));
    const user = userEvent.setup();
    renderApp({ path: inboxItemPath(`release:${releaseId}`, { category: "source" }) });
    return { ...context, matches: context.matches, user, base: `/api/v1/admin/curation/releases/${releaseId}` };
  }
  const rowOf = (table: ReturnType<typeof within>, name: string) => {
    const row = table.getByText(name).closest("li");
    if (row === null) throw new Error(`缺少来源行：${name}`);
    return within(row);
  };

  it("查询出错的专辑在列表里标明，写出原因、上次和下次的时间，可以粘贴编号对应", async () => {
    const failed = failedLookup();
    const { api, user, base, matches } = unresolvedSetup(failed);
    const region = await sources();
    expect(within(region).getByRole("heading", { name: "外部来源查询出错" })).toBeTruthy();
    expect(within(issueList()).getByRole("link", { name: /^潮线以北.*外部来源查询出错$/ })).toBeTruthy();
    const row = rowOf(within(region), "MusicBrainz");
    expect(row.getByText("查询出错")).toBeTruthy();
    expect(row.getByText(`返回的内容无效 · ${formatUpcomingTime(failed.retry_at ?? "")} 重试`)).toBeTruthy();
    expect(row.getByText(`上次查询 ${formatDateTime(failed.failed_at ?? "")}`)).toBeTruthy();

    await user.type(row.getByRole("textbox", { name: "MusicBrainz 发行编号或地址" }), matches.matching.external_id);
    await user.click(row.getByRole("button", { name: "预览此发行" }));
    await user.click(await row.findByRole("button", { name: "就是这张" }));
    expect(await screen.findByText(/已对应到 MusicBrainz/)).toBeTruthy();
    expect(api.requestsTo("POST", `${base}/external-match`)[0]?.body).toEqual({ entity: "release", source: "musicbrainz", external_id: matches.matching.external_id });
  });

  it("查询出错的专辑可以确认都不匹配，撤销后回到查询出错", async () => {
    const { api, user, base } = unresolvedSetup(failedLookup());
    const table = within(await sources());
    await user.click(table.getByRole("button", { name: "确认都不匹配…" }));
    await user.type(table.getByRole("textbox", { name: "不匹配的原因" }), "没有发行过");
    await user.click(table.getByRole("button", { name: "确认都不匹配" }));
    expect(await screen.findByText(/已确认外部来源里没有这张专辑/)).toBeTruthy();
    expect(api.requestsTo("POST", `${base}/match-dismissal`)[0]?.body).toEqual({ scope: "release", reason: "没有发行过" });
    expect(await table.findByText("已确认不匹配")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "撤销" }));
    expect(await rowOf(table, "MusicBrainz").findByText("查询出错")).toBeTruthy();
    expect(await within(issueList()).findByRole("link", { name: /^潮线以北.*外部来源查询出错$/ })).toBeTruthy();
  });

  it.each([
    ["在等重试", failedLookup({ state: "try_later", reason: "source_unavailable" }), "等待重试", "等待重试"],
    ["还没轮到", null, "还没有结论", "还没查"],
  ] as const)("来源%s时写明状态，不说都没认出，也没有可以确认的来源", async (_case, unresolved, title, text) => {
    unresolvedSetup(unresolved);
    const region = await sources();
    expect(within(region).getByRole("heading", { name: `外部来源${title}` })).toBeTruthy();
    const row = rowOf(within(region), "MusicBrainz");
    expect(row.getByText(text)).toBeTruthy();
    expect(row.getByRole("textbox", { name: "MusicBrainz 发行编号或地址" })).toBeTruthy();
    expect(within(region).queryByRole("button", { name: "确认都不匹配…" })).toBeNull();
  });

  it("线索不足与修正搁置分别提供重查和重新修正", async () => {
    const { api, governance, curation } = setup();
    const releaseId = releaseOf(albumA());
    seedIssues(governance, releaseId, {
      unidentified: { mode: "no_match", method: "search", basis: "a".repeat(64), status: "open", review: null },
      correctionShelved: { scopes: [{ directory_key: "alpha", last_error: "missing_row", attempts: 3, model: "synthetic-model" }], basis: "b".repeat(64), status: "open", review: null },
    });
    enableCuration(curation);
    const user = userEvent.setup();
    renderApp({ path: inboxItemPath(`release:${releaseId}`) });
    expect(await within(await sources()).findByText("线索不足，没法查")).toBeTruthy();
    const shelved = within(sectionOf(await detailOf("Alpha Suites"), "修正搁置"));
    expect(shelved.getByText("alpha")).toBeTruthy();
    expect(shelved.getByText("missing_row · 已尝试 3 次 · synthetic-model")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "重新查询" }));
    expect(api.requestsTo("POST", `/api/v1/admin/curation/releases/${releaseId}/recheck`)).toHaveLength(1);
    await user.click(shelved.getByRole("button", { name: "重新修正" }));
    expect(await screen.findByText(/已重新加入修正队列/)).toBeTruthy();
    const [retry] = api.requestsTo("POST", `/api/v1/admin/curation/releases/${releaseId}/correction`);
    expect(retry?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
  });
});

describe("待处理：封面", () => {
  it("“不设封面”带上固定理由：后端要求保持没有封面时必须写理由", async () => {
    const { api, governance, catalog } = setup();
    const group = albumGroup(11, { title: "没有封面的专辑" });
    const id = group.representative.id;
    catalog.groups.push(group);
    seedIssues(governance, id, { artworkMissing: { links: [], basis: "c".repeat(64), status: "open", reason: null, review: null } });
    renderApp({ path: inboxItemPath(`release:${id}`) });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "不设封面：没有封面" }));
    expect(await screen.findByText(/已将“没有封面”标记为已核对/)).toBeTruthy();
    expect(api.requestsTo("POST", reviewPath(id))[0]?.body).toEqual({ expected_revision: expect.any(Number), issue: "artwork_missing", action: "review", basis: "c".repeat(64), reason: "管理员选择不设封面" });
  });
});

describe("待处理：插件给的资料", () => {
  function pluginDataSetup() {
    const { api, governance, catalog } = setup();
    const group = albumGroup(10, { title: "插件资料专辑", artwork: true });
    const id = group.representative.id;
    catalog.groups.push(group);
    const artwork: FieldIssueDTO = {
      kind: "plugin_unverified", field: "artwork", issue: "plugin_unverified:artwork",
      track_id: null, track_title: null, disc: null, position: null,
      value: null, reason_code: "plugin_unverified", candidates: [], candidate_track_counts: null,
      reviewable: true, basis: "a".repeat(64), status: "open", review: null,
      plugin: { source: inboxPlugin.id, source_name: inboxPlugin.name, external_id: "" },
    };
    const trackId = "00000000-0000-4000-8000-000000000110";
    const lyrics: FieldIssueDTO = {
      ...artwork, field: "lyrics", issue: `plugin_unverified:${trackId}:lyrics`,
      track_id: trackId, track_title: "海上回声", disc: 1, position: 2, basis: "b".repeat(64),
    };
    const lines = ["第一行合成歌词", "第二行合成歌词", "第三行合成歌词", "第四行不在预览"];
    let currentLyrics = { kind: "plain", source: "online", lines: lines.map((line) => ({ start_ms: null, text: line })) };
    const lyricsPath = `/api/v1/tracks/${trackId}/lyrics`;
    api.on("GET", lyricsPath, () => jsonResponse(200, { track_id: trackId, lyrics: currentLyrics.lines.length === 0 ? null : currentLyrics }));
    const operationId = seedAutoOperation(governance, {
      type: "track_external_lyrics", releaseId: id, provider: inboxPlugin.id,
      changes: { kind: "track_external_lyrics", track: { id: trackId, title: "海上回声" }, source: inboxPlugin.id, external_id: "synthetic-lyrics", lyrics_kind: "plain", lines: lines.length },
      restore: () => {
        currentLyrics = { ...currentLyrics, lines: [] };
        const state = governance.issues.get(id);
        if (state !== undefined) state.seed = { ...state.seed, extraFields: [artwork] };
      },
    });
    seedIssues(governance, id, { extraFields: [artwork, { ...lyrics, evidence: { operation_id: operationId } }] });
    renderApp({ path: inboxItemPath(`release:${id}`) });
    return { api, id, governance, operationId, lyricsPath, user: userEvent.setup() };
  }

  it("显示封面、歌词预览和插件名，保留封面提交资料的核对键", async () => {
    const { api, id, governance, user } = pluginDataSetup();
    const section = await screen.findByRole("region", { name: /插件给的资料.*合成唱片档案/ });
    const media = within(section);
    expect(section.querySelector("img")?.getAttribute("src")).toBeTruthy();
    expect(await media.findByText("第三行合成歌词")).toBeTruthy();
    expect(media.queryByText("第四行不在预览")).toBeNull();
    expect(media.getByText(/海上回声/)).toBeTruthy();
    const cover = media.getByText("封面").closest("li");
    if (cover === null) throw new Error("缺少封面条目");
    await user.click(within(cover).getByRole("button", { name: "保留：封面（插件资料未核对）" }));
    await waitFor(() => expect(releaseIssuesOf(governance, id)?.fields[0]?.status).toBe("reviewed"));
    expect(api.requestsTo("POST", reviewPath(id))[0]?.body).toMatchObject({ action: "review", issue: "plugin_unverified:artwork", basis: "a".repeat(64) });
    await waitFor(() => expect(media.queryByText("封面")).toBeNull());
  });

  it("撤销歌词使用原操作编号，歌词条目随写入撤销一起消失", async () => {
    const { api, user, operationId, lyricsPath } = pluginDataSetup();
    expect(await screen.findByText("第一行合成歌词")).toBeTruthy();
    expect(api.requestsTo("GET", lyricsPath)).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "撤销插件给的歌词" }));
    expect(await screen.findByText("已撤销插件给的资料。")).toBeTruthy();
    expect(api.requestsTo("POST", `/api/v1/operations/${operationId}/revert`)).toHaveLength(1);
    await waitFor(() => expect(screen.queryByText("第一行合成歌词")).toBeNull());
    expect(screen.getByRole("region", { name: /插件给的资料/ })).toBeTruthy();
  });
});

describe("操作记录里的核对", () => {
  it("核对与撤销核对各有一条记录，名称与改动行写明问题；只有最近一条可以撤销", async () => {
    const { governance } = setup();
    const releaseId = releaseOf(albumA());
    const detail = respondToReleaseIssues(governance, releaseId).body as { grouping: { basis: string }; missing_tracks: { basis: string } };
    const review = (issue: string, revision: number, basis: string | undefined, key: string) => {
      const result = respondToIssueReview(governance, releaseId, key, { expected_revision: revision, issue, action: basis === undefined ? "unreview" : "review", basis });
      if (result.status !== 200) throw new Error(`种子核对失败：${JSON.stringify(result.body)}`);
    };
    review("grouping", 1, detail.grouping.basis, "20000000-0000-4000-8000-000000000001");
    review("missing_tracks", 2, detail.missing_tracks.basis, "20000000-0000-4000-8000-000000000002");
    review("grouping", 3, undefined, "20000000-0000-4000-8000-000000000003");
    renderApp({ path: "/settings/operations" });
    const list = await screen.findByRole("group", { name: "操作记录" });
    const rows = Array.from(list.querySelectorAll<HTMLLIElement>(":scope > section > ul > li"));
    expect(rows.map((row) => [within(row).getByText(/^核对问题$|^撤销核对$/).textContent, within(row).getByText(/：(标记为已核对|取消核对)$/).textContent])).toEqual([
      ["核对问题", "归组冲突：取消核对"],
      ["核对问题", "缺失曲目（1 首）：标记为已核对"],
      ["核对问题", "归组冲突：标记为已核对"],
    ]);
    const [latest, original] = rows;
    if (latest === undefined || original === undefined) throw new Error("缺少核对操作记录");
    expect(within(original).getAllByText("之后已有修改")).not.toHaveLength(0);

    // 在操作记录页撤销最近一条（取消核对）：确认对话框写明会改回什么，成功提示说的是核对，不是字段修改。
    const user = userEvent.setup();
    await user.click(within(latest).getByRole("button", { name: /^撤销/ }));
    const confirm = await screen.findByRole("dialog", { name: "撤销此次核对？" });
    expect(within(confirm).getByText("归组冲突：标记为已核对")).toBeTruthy();
    await user.click(within(confirm).getByRole("button", { name: "撤销" }));
    expect(await screen.findByText("已撤销此次核对，问题已恢复为之前的状态")).toBeTruthy();
  });
});
