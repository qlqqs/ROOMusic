import { fireEvent, isInaccessible, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { decodeReleaseDetail, type ReleaseGroupSummaryDTO } from "../features/catalog/api/decoders";
import type { ReleaseMatchResultDTO } from "../features/curation/api/decoders";
import { formatDateTime, formatUpcomingTime } from "../shared/lib/time";
import { sampleBody } from "../test/api-samples";
import { albumGroup, albumGroups, catalogDataOf, groupDetailOf, mediaOf, releaseDetailOf, releaseEvidenceOf, releaseVersions, seedEvidenceComparison } from "../test/catalog-data";
import { curationDataOf, unmatchedResult } from "../test/curation-data";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { jsonResponse, sampleResponse } from "../test/http";
import { failedLookup, matchedMusicBrainz, matchResultsFixture, seedMatches } from "../test/matches-data";
import { renderApp } from "../test/render-app";

/** 双碟三首曲目的专辑：详情按摘要合成，两张介质各 2 首与 1 首，总时长 344 秒（5:44）。 */
const symphonies = (overrides: Parameters<typeof albumGroup>[1] = {}) =>
  albumGroup(1, { title: "Sample Symphonies", album_artist: "Sample Orchestra", artist: "Sample Orchestra", year: 1998, medium_count: 2, track_count: 3, artwork: true, ...overrides });

function setup(options: { role?: "admin" | "user"; groups?: ReleaseGroupSummaryDTO[] } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: options.role === "user" ? "listener" : "curator" });
  installOverviewApi(api);
  const catalog = installCatalogApi(api, { groups: options.groups ?? [symphonies()] });
  return { api, catalog };
}

type Api = ReturnType<typeof setup>["api"];

const heading = (name: string) => screen.findByRole("heading", { level: 1, name });
const groupRequests = (api: Api) => api.requestsTo("GET", /^\/api\/v1\/release-groups\/[^/]+$/);
const releaseRequests = (api: Api) => api.requestsTo("GET", /^\/api\/v1\/releases\/[^/]+$/);
const evidenceRequests = (api: Api) => api.requestsTo("GET", /^\/api\/v1\/releases\/[^/]+\/evidence$/);
const trackRows = () => Array.from(document.querySelectorAll<HTMLLIElement>("ol > li"));
/** 页头里“全部曲目”那一行（全部曲目共有的署名）；没有时是 null。 */
const sharedCreditsText = () => Array.from(document.querySelectorAll("header p")).find((line) => line.textContent.startsWith("全部曲目"))?.textContent ?? null;
/** 曲目行自身的文字（序号、标题、艺人与作曲栏、时长、标记），不含播放器放进行末插槽的动作；插槽内容由播放器测试覆盖。 */
function rowFacts(row: Element | undefined): string | null | undefined {
  if (row === undefined) return undefined;
  const copy = row.cloneNode(true) as Element;
  for (const child of Array.from(copy.children)) if (child.querySelector("button") !== null) child.remove();
  return copy.textContent;
}
const searchOf = (history: { location: { search: string } }) => new URLSearchParams(history.location.search);

/** 头部概况里的一项（读屏标签 + 值）；概况列表只显示值。 */
function headerFact(label: string): string | null {
  const list = screen.getByRole("list", { name: "概况" });
  const item = Array.from(list.querySelectorAll("li")).find((li) => li.textContent?.startsWith(`${label}：`));
  return item?.textContent?.slice(`${label}：`.length) ?? null;
}

describe("专辑详情：单版本", () => {
  it("标题与专辑艺人、头部概况、侧栏发行信息；只有专辑艺人时不显示制作人员；没有版本导航与“个版本”字样", async () => {
    const album = symphonies();
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });

    const title = await heading("Sample Symphonies");
    expect(title.closest("header")?.textContent).toContain("Sample Orchestra");
    expect(document.title).toBe("Sample Symphonies · ROOMusic");
    await screen.findByText("Track 1-01");

    expect(headerFact("年份")).toBe("1998");
    expect(headerFact("流派")).toBe("Classical · Baroque");
    expect(headerFact("介质")).toBe("2 张碟");
    expect(headerFact("曲目")).toBe("3 首");
    expect(headerFact("总时长")).toBe("6 分钟");
    const [firstFact] = within(screen.getByRole("list", { name: "概况" })).getAllByRole("listitem");
    expect(firstFact?.hasAttribute("data-line-start")).toBe(true);

    const aside = screen.getByRole("complementary", { name: "发行信息" });
    // 单版本的组：区块叫“发行信息”，页面上没有“此版本”之类的版本字样。
    const facts = within(within(aside).getByRole("region", { name: "发行信息" }));
    expect(facts.getByText("厂牌").nextElementSibling?.textContent).toBe("Sample Label");
    expect(facts.getByText("编号").nextElementSibling?.textContent).toBe("SL-0001");
    expect(facts.getByText("条码").nextElementSibling?.textContent).toBe("0123456789012");
    expect(facts.getByText("版本说明").nextElementSibling?.textContent).toBe("Remastered");
    expect(facts.queryByText("来源类型")).toBeNull(); // 没有值的条目不列出
    expect(within(aside).queryByRole("region", { name: "制作人员" })).toBeNull();

    expect(screen.queryByRole("navigation", { name: "发行" })).toBeNull();
    expect(screen.queryByText(/个发行/)).toBeNull();
    expect(screen.queryByText("此发行")).toBeNull();
    expect(screen.queryByRole("link", { name: /^发行 \d/ })).toBeNull();
    expect(screen.getByRole("link", { name: "返回专辑列表" }).getAttribute("href")).toBe("/albums");
  });

  it("头部先用组详情里的摘要渲染，曲目区单独显示加载态；版本详情到达后补上流派与总时长", async () => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    api.on("GET", /^\/api\/v1\/releases\/[^/]+$/, async () => {
      await gate;
      return sampleResponse("errors/not-found-release");
    });
    renderApp({ path: `/albums/${album.id}` });

    expect(await heading("Sample Symphonies")).toBeTruthy();
    expect(headerFact("年份")).toBe("1998");
    expect(headerFact("曲目")).toBe("3 首");
    expect(screen.getByText("正在加载曲目…")).toBeTruthy();
    expect(screen.queryByText("流派")).toBeNull();
    expect(screen.queryByText("总时长")).toBeNull();
    release();
  });

  it("没有额外发行信息的版本：没有发行信息区块（不写“暂无”或“未知”），也没有制作人员区块", async () => {
    const album = symphonies();
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(
      album.representative.id,
      releaseDetailOf(album.representative, { genres: [], catalog_number: null, edition: null, label: null, barcode: null, credits: [] }),
    );
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");
    expect(screen.queryByRole("region", { name: "发行信息" })).toBeNull();
    expect(screen.queryByText("暂无更多发行信息。")).toBeNull();
    expect(screen.queryByRole("region", { name: "制作人员" })).toBeNull();
    expect(screen.queryByText("流派")).toBeNull();
    expect(screen.queryByText("未知")).toBeNull();
  });

  it("年份未知时不显示年份项", async () => {
    const album = symphonies({ year: null });
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");
    expect(headerFact("年份")).toBeNull();
  });

  it("标题超过 80 个字符：完整显示并降一级字号；短标题不降", async () => {
    const long = "长".repeat(90);
    const album = symphonies({ title: long });
    setup({ groups: [album] });
    const { view } = renderApp({ path: `/albums/${album.id}` });
    const title = await heading(long);
    expect(title.closest("[data-compact]") !== null).toBe(true);
    view.unmount();

    const shortAlbum = symphonies({ title: "短标题" });
    setup({ groups: [shortAlbum] });
    renderApp({ path: `/albums/${shortAlbum.id}` });
    expect((await heading("短标题")).closest("[data-compact]") !== null).toBe(false);
  });
});

describe("专辑详情：介质与曲目", () => {
  const original = Element.prototype.scrollIntoView;
  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn();
  });
  afterEach(() => {
    Element.prototype.scrollIntoView = original;
  });

  it("多张介质逐段列出：每段一个标题与曲目列表；只有两张时没有跳转链接，表头只在第一张出现", async () => {
    const album = symphonies();
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");

    const first = within(screen.getByRole("region", { name: /^第 1 张/ }));
    const second = within(screen.getByRole("region", { name: /^第 2 张/ }));
    expect(first.getAllByRole("listitem")).toHaveLength(2);
    expect(second.getAllByRole("listitem")).toHaveLength(1);
    expect(first.getByRole("heading", { level: 3 }).textContent).toBe("第 1 张，2 首");
    // 艺人都与专辑艺人相同时没有艺人一栏；全部曲目共同的作曲与指挥只在页头列一次，曲目行不再重复。
    const row = first.getAllByRole("listitem")[0];
    expect(rowFacts(row)).toBe("1Track 1-011:51");
    expect(sharedCreditsText()).toBe("全部曲目：作曲： Sample Composer；指挥： Sample Conductor");
    // 播放动作在行末单独的插槽里，不混进曲目事实。
    if (row === undefined) throw new Error("缺少曲目行");
    expect(within(row).getByRole("button", { name: "从此曲目开始播放" })).toBeTruthy();
    expect(first.getAllByRole("listitem")[1]?.textContent).toContain("2:01");
    expect(second.getByText("1:52")).toBeTruthy();
    // 不显示来源文件名。
    expect(screen.queryByText(/\.flac/)).toBeNull();

    // 两张碟一眼看得全，不需要页内跳转；表头不在每张碟上重复。
    expect(screen.queryByRole("navigation", { name: "介质" })).toBeNull();
    const columnHeaders = (region: ReturnType<typeof within>) => region.queryAllByText("时长");
    expect(columnHeaders(first)).toHaveLength(1);
    expect(columnHeaders(second)).toHaveLength(0);
  });

  it("三张及以上介质：顶部有跳到每一张的胶囊（碟号与曲数）；点“第 2 张”滚到该段标题、把焦点放上去并标成当前，地址与历史不变", async () => {
    const album = symphonies({ medium_count: 3, track_count: 4 });
    setup({ groups: [album] });
    const { history } = renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");
    const jump = within(screen.getByRole("navigation", { name: "介质" }));
    expect(jump.getAllByRole("link").map((link) => link.getAttribute("aria-label"))).toEqual(["第 1 张，2 首", "第 2 张，1 首", "第 3 张，1 首"]);
    const length = history.length;
    const location = history.location.href;

    await userEvent.click(within(screen.getByRole("navigation", { name: "介质" })).getByRole("link", { name: "第 2 张，1 首" }));
    const target = screen.getByRole("heading", { level: 3, name: /^第 2 张/ });
    expect(document.activeElement).toBe(target);
    expect(within(screen.getByRole("navigation", { name: "介质" })).getByRole("link", { current: "location" }).getAttribute("aria-label")).toBe("第 2 张，1 首");
    expect(Element.prototype.scrollIntoView).toHaveBeenCalled();
    expect(history.length).toBe(length);
    expect(history.location.href).toBe(location);
  });

  it("只有一张介质：直接是曲目列表，没有分段标题与跳转链接", async () => {
    const album = symphonies({ medium_count: 1, track_count: 3 });
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 01");
    expect(trackRows()).toHaveLength(3);
    expect(screen.queryByRole("navigation", { name: "介质" })).toBeNull();
    expect(screen.queryByRole("heading", { level: 3 })).toBeNull();
    expect(headerFact("介质")).toBeNull();
  });

  it("艺人和作曲分栏，其他署名在曲目信息里显示；未知时长写“—”并给读屏“时长未知”", async () => {
    const album = symphonies({ medium_count: 1, track_count: 3 });
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(
      album.representative.id,
      releaseDetailOf(album.representative, {
        media: mediaOf(album.representative, (_medium, track) =>
          track === 2 ? { artist: "Sample Soloist", credits: [], duration_seconds: null } : track === 3 ? { title: "", credits: [{ role: "mixer", name: "Someone" }] } : {},
        ),
      }),
    );
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 01");

    const rows = trackRows();
    expect(rowFacts(rows[0])).toBe("1Track 01艺人：Sample Orchestra作曲：Sample Composer1:51");
    expect(rowFacts(rows[1])).toBe("2Track 02艺人：Sample Soloist—时长未知");
    await userEvent.click(screen.getByText("Track 01"));
    let info = within(screen.getByRole("region", { name: "曲目信息" }));
    expect(info.queryByText("艺人", { exact: true })).toBeNull();
    expect(info.getByText("作曲").nextElementSibling?.textContent).toBe("Sample Composer");
    expect(info.getByText("指挥").nextElementSibling?.textContent).toBe("Sample Conductor");
    await userEvent.click(screen.getByText("Track 02"));
    info = within(screen.getByRole("region", { name: "曲目信息" }));
    expect(info.getByText("艺人").nextElementSibling?.textContent).toBe("Sample Soloist");
    expect(info.queryByText("作曲", { exact: true })).toBeNull();
    // 标题缺失写“（无标题）”；未知角色在曲目信息里原样显示。
    expect(rowFacts(rows[2])).toBe("3（无标题）艺人：Sample Orchestra2:11");
    await userEvent.click(screen.getByText("（无标题）"));
    info = within(screen.getByRole("region", { name: "曲目信息" }));
    expect(info.getByText("mixer").nextElementSibling?.textContent).toBe("Someone");
    // 有一首的时长未知，就不写总时长。
    expect(screen.queryByText("总时长")).toBeNull();
    // 不是每一首都有的署名不上提到页头。
    expect(sharedCreditsText()).toBeNull();
  });

  it("全部曲目共有的署名只在页头列一次：同一位作曲上提，各首不同的指挥留在曲目信息", async () => {
    const album = symphonies({ medium_count: 1, track_count: 3 });
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(
      album.representative.id,
      releaseDetailOf(album.representative, {
        media: mediaOf(album.representative, (_medium, track) => ({
          credits: [
            { role: "composer", name: "Sample Composer" },
            { role: "conductor", name: `Conductor ${track}` },
            ...(track === 1 ? [{ role: "performer", name: "Sample Orchestra" }] : []),
          ],
        })),
      }),
    );
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 01");
    expect(sharedCreditsText()).toBe("全部曲目：作曲： Sample Composer");
    for (const [index, row] of trackRows().entries()) {
      expect(row.textContent).not.toContain("Conductor");
      await userEvent.click(row);
      const info = within(screen.getByRole("region", { name: "曲目信息" }));
      expect(info.queryByText("作曲", { exact: true })).toBeNull();
      expect(info.queryByText("Sample Composer")).toBeNull();
      expect(info.queryByText("Sample Orchestra")).toBeNull();
      expect(info.getByText("指挥").nextElementSibling?.textContent).toBe(`Conductor ${index + 1}`);
    }
  });

  it("只有一首曲目：署名保留在曲目信息，页头没有“全部曲目”", async () => {
    const album = symphonies({ medium_count: 1, track_count: 1 });
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 01");
    expect(sharedCreditsText()).toBeNull();
    await userEvent.click(screen.getByText("Track 01"));
    const info = within(screen.getByRole("region", { name: "曲目信息" }));
    expect(info.getByText("作曲").nextElementSibling?.textContent).toBe("Sample Composer");
    expect(info.getByText("指挥").nextElementSibling?.textContent).toBe("Sample Conductor");
  });

  it("整张都是 CUE 分轨：页头概况写一次“CUE 分轨”，曲目行不再逐行标出（取自真实的 CUE 样本）", async () => {
    const cue = decodeReleaseDetail(sampleBody("releases/get-cue"));
    const album = albumGroup(1, { title: cue.title, artist: cue.artist, album_artist: cue.album_artist ?? "Sample Cue Artist", year: cue.year, medium_count: 1, track_count: 2 });
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(album.representative.id, { ...cue, id: album.representative.id });
    renderApp({ path: `/albums/${album.id}` });

    await screen.findByText("Cue One");
    expect(screen.getByText("Cue Two")).toBeTruthy();
    expect(headerFact("来源")).toBe("CUE 分轨");
    expect(screen.getAllByText("CUE 分轨")).toHaveLength(1);
    expect(trackRows().map((row) => rowFacts(row))).toEqual(["1Cue One2:00", "2Cue Two2:00"]);
    expect(headerFact("总时长")).toBe("4 分钟");
  });

  it("CUE 分轨与普通文件混在一个版本里：只给 CUE 分轨的那几行标出", async () => {
    const cue = decodeReleaseDetail(sampleBody("releases/get-cue"));
    const [medium] = cue.media;
    if (medium === undefined) throw new Error("CUE 样本缺少介质");
    const [cueTrack, plainTrack] = medium.tracks;
    if (cueTrack === undefined || plainTrack === undefined) throw new Error("CUE 样本缺少曲目");
    const mixed = { ...cue, media: [{ ...medium, tracks: [cueTrack, { ...plainTrack, source_kind: "file" as const, cue: null }] }] };
    const album = albumGroup(1, { title: cue.title, artist: cue.artist, album_artist: cue.album_artist ?? "Sample Cue Artist", year: cue.year, medium_count: 1, track_count: 2 });
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(album.representative.id, { ...mixed, id: album.representative.id });
    renderApp({ path: `/albums/${album.id}` });

    await screen.findByText("Cue One");
    expect(headerFact("来源")).toBeNull();
    expect(trackRows().map((row) => rowFacts(row))).toEqual(["1Cue OneCUE 分轨2:00", "2Cue Two2:00"]);
  });

  it("一千首曲目的版本可以渲染，计数带千位分隔符", async () => {
    const album = symphonies({ medium_count: 1, track_count: 1000 });
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    expect(await screen.findByText("Track 1000", {}, { timeout: 8000 })).toBeTruthy();
    expect(trackRows()).toHaveLength(1000);
    expect(headerFact("曲目")).toBe("1,000 首");
  }, 15_000);

  it("十二张介质：跳转链接与分段都按顺序，介质标题缺省不重复", async () => {
    const album = symphonies({ medium_count: 12, track_count: 24 });
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 12-02");
    const jump = within(screen.getByRole("navigation", { name: "介质" }));
    expect(jump.getAllByRole("link")).toHaveLength(12);
    expect(screen.getAllByRole("heading", { level: 3 }).map((item) => item.textContent?.split("，")[0])).toEqual(Array.from({ length: 12 }, (_, index) => `第 ${index + 1} 张`));
  });

  it("没有任何介质或曲目：说明没有可显示的曲目", async () => {
    const album = symphonies({ medium_count: 1, track_count: 0 });
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(album.representative.id, releaseDetailOf(album.representative, { media: [] }));
    renderApp({ path: `/albums/${album.id}` });
    expect(await screen.findByText("此发行没有可显示的曲目。")).toBeTruthy();
  });
});

describe("专辑详情：曲目选中与信息", () => {
  it("按接口顺序显示曲目，缺号时列表提供读屏文字，曲目信息只显示碟号和时长", async () => {
    const album = symphonies();
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(album.representative.id, releaseDetailOf(album.representative, {
      media: mediaOf(album.representative, (medium, track) => (
        medium === 1 ? { position: track === 1 ? 7 : 0 } : {}
      )),
    }));
    renderApp({ path: `/albums/${album.id}` });

    const firstDisc = within(await screen.findByRole("region", { name: /^第 1 张/ }));
    const rows = firstDisc.getAllByRole("listitem");
    expect(rows.map(rowFacts)).toEqual(["7Track 1-011:51", "—曲号未知Track 1-022:01"]);
    const [knownRow, unknownRow] = rows;
    if (knownRow === undefined || unknownRow === undefined) throw new Error("缺少曲目行");
    const unknown = within(unknownRow);
    expect(unknown.getByText("—").getAttribute("aria-hidden")).toBe("true");
    expect(isInaccessible(unknown.getByText("曲号未知"))).toBe(false);
    expect(within(knownRow).queryByText("曲号未知")).toBeNull();

    await userEvent.click(unknown.getByText("Track 1-02"));
    let info = within(screen.getByRole("region", { name: "曲目信息" }));
    expect(info.getByText("第 1 张 · 2:01")).toBeTruthy();
    expect(info.queryByText(/第 \d+ 首/)).toBeNull();

    await userEvent.click(within(knownRow).getByText("Track 1-01"));
    info = within(screen.getByRole("region", { name: "曲目信息" }));
    expect(info.getByText("第 1 张 · 第 7 首 · 1:51")).toBeTruthy();
  });

  it("单击行在发行信息后显示曲目信息，再次单击、Esc 或关闭按钮取消选中", async () => {
    const album = symphonies({ medium_count: 1, track_count: 2 });
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(album.representative.id, releaseDetailOf(album.representative, {
      credits: [{ role: "album_artist", name: "Sample Orchestra" }, { role: "producer", name: "Sample Producer" }],
    }));
    renderApp({ path: `/albums/${album.id}` });
    const title = await screen.findByText("Track 01");
    const row = title.closest("li");
    if (row === null) throw new Error("缺少曲目行");
    await userEvent.click(title);
    expect(row.hasAttribute("data-selected")).toBe(true);
    expect(within(row).getByText("，已选中")).toBeTruthy();
    const aside = screen.getByRole("complementary", { name: "发行信息" });
    expect(within(aside).getAllByRole("region").map((region) => within(region).getByRole("heading").textContent)).toEqual(["发行信息", "制作人员", "曲目信息"]);
    const credits = within(screen.getByRole("region", { name: "制作人员" }));
    expect(credits.getByText("制作人").nextElementSibling?.textContent).toBe("Sample Producer");
    expect(credits.queryByText("专辑艺人")).toBeNull();
    const info = within(screen.getByRole("region", { name: "曲目信息" }));
    expect(info.getByText("第 1 首 · 1:51")).toBeTruthy();
    expect(info.queryByText("艺人", { exact: true })).toBeNull();
    expect(info.queryByText("Sample Composer")).toBeNull();
    expect(info.queryByText("Sample Conductor")).toBeNull();
    await userEvent.click(title);
    expect(screen.queryByRole("region", { name: "曲目信息" })).toBeNull();
    expect(row.hasAttribute("data-selected")).toBe(false);
    await userEvent.click(title);
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("region", { name: "曲目信息" })).toBeNull();
    await userEvent.click(title);
    await userEvent.click(screen.getByRole("button", { name: "关闭曲目信息" }));
    expect(screen.queryByRole("region", { name: "曲目信息" })).toBeNull();
  });

  it("右键和更多菜单的曲目信息项都选中对应行并聚焦标题", async () => {
    const album = symphonies({ medium_count: 1, track_count: 2 });
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 01");
    for (const [index, row] of trackRows().entries()) {
      if (index === 0) fireEvent.contextMenu(row, { button: 2, clientX: 100, clientY: 100 });
      else await userEvent.click(within(row).getByRole("button", { name: "更多操作" }));
      const menu = screen.getByRole("menu");
      expect(within(menu).getAllByRole("menuitem").at(-1)?.textContent).toBe("曲目信息");
      await userEvent.click(within(menu).getByRole("menuitem", { name: "曲目信息" }));
      expect(row.hasAttribute("data-selected")).toBe(true);
      const info = screen.getByRole("region", { name: "曲目信息" });
      expect(within(info).getByText(`Track 0${index + 1}`)).toBeTruthy();
      expect(document.activeElement).toBe(within(info).getByRole("heading", { name: "曲目信息" }));
      await userEvent.click(screen.getByRole("button", { name: "关闭曲目信息" }));
    }
  });
});

describe("专辑详情：修正曲目信息（M7 I）", () => {
  it("管理员在曲目菜单里修正曲目标题：只提交改了的字段，带曲目自己的版本号；成员没有这一项", async () => {
    const album = symphonies({ medium_count: 1, track_count: 2 });
    const { api } = setup({ groups: [album] });
    api.on("GET", /^\/api\/v1\/tracks\/[^/]+\/corrections$/, () => sampleResponse("tracks/corrections-get"));
    api.on("PATCH", /^\/api\/v1\/tracks\/[^/]+\/corrections$/, () => sampleResponse("tracks/corrections-patched"));
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 01");
    const [row] = trackRows();
    if (row === undefined) throw new Error("缺少曲目行");
    await userEvent.click(within(row).getByRole("button", { name: "更多操作" }));
    await userEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "修正曲目信息…" }));
    const dialog = await screen.findByRole("dialog", { name: /修正曲目信息/ });
    const title = await within(dialog).findByRole("group", { name: /曲目标题/ });
    expect(within(title).getByText("扫描结果不确定")).toBeTruthy();
    await userEvent.click(within(title).getByRole("radio", { name: "自定义" }));
    const input = within(title).getByRole("textbox", { name: "曲目标题（自定义）" });
    await userEvent.clear(input);
    await userEvent.click(within(dialog).getByRole("button", { name: "保存修改" }));
    expect(within(dialog).getByText("曲目标题不能留空。")).toBeTruthy();
    await userEvent.type(input, "前奏曲");
    expect(within(dialog).getByText("将修改：曲目标题。")).toBeTruthy();
    await userEvent.click(within(dialog).getByRole("button", { name: "保存修改" }));
    await waitFor(() => expect(api.requestsTo("PATCH", /\/api\/v1\/tracks\/[^/]+\/corrections$/)[0]?.body).toEqual({ expected_revision: 1, changes: { title: { mode: "set", value: "前奏曲" } } }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("曲号、碟号、角色署名、作品与歌词也能修正：一行一项的字段按行解析，空内容是留空，格式不对就地提示", async () => {
    const album = symphonies({ medium_count: 1, track_count: 1 });
    const { api } = setup({ groups: [album] });
    api.on("GET", /^\/api\/v1\/tracks\/[^/]+\/corrections$/, () => sampleResponse("tracks/corrections-get"));
    api.on("PATCH", /^\/api\/v1\/tracks\/[^/]+\/corrections$/, () => sampleResponse("tracks/corrections-patched"));
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 01");
    const [row] = trackRows();
    if (row === undefined) throw new Error("缺少曲目行");
    await userEvent.click(within(row).getByRole("button", { name: "更多操作" }));
    await userEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "修正曲目信息…" }));
    const dialog = await screen.findByRole("dialog", { name: /修正曲目信息/ });
    await within(dialog).findByRole("group", { name: /曲目标题/ });
    expect(within(dialog).getAllByRole("group").map((group) => group.querySelector("legend")?.textContent)).toEqual([
      "曲目标题人工修正",
      "曲目艺人",
      "曲号",
      "碟号",
      "角色署名",
      "作品",
      "歌词",
    ].map((name) => (name === "曲目标题人工修正" ? expect.stringMatching(/^曲目标题/) : name)));

    const group = (name: string) => within(dialog).getByRole("group", { name: new RegExp(`^${name}`) });
    const custom = async (name: string) => {
      await userEvent.click(within(group(name)).getByRole("radio", { name: "自定义" }));
      return within(group(name)).getByRole("textbox", { name: `${name}（自定义）` });
    };
    const disc = await custom("碟号");
    await userEvent.clear(disc);
    await userEvent.type(disc, "零");
    expect(within(dialog).getByText("请填写从 1 开始的碟号。")).toBeTruthy();
    await userEvent.clear(disc);
    await userEvent.type(disc, "2");
    const credits = await custom("角色署名");
    await userEvent.type(credits, "作曲：张三{enter}lyricist: 李四");
    const works = await custom("作品");
    await userEvent.type(works, "无题");
    await custom("歌词");
    await userEvent.click(within(dialog).getByRole("button", { name: "保存修改" }));
    await waitFor(() =>
      expect(api.requestsTo("PATCH", /\/api\/v1\/tracks\/[^/]+\/corrections$/)[0]?.body).toEqual({
        expected_revision: 1,
        changes: {
          disc_number: { mode: "set", value: 2 },
          role_credits: { mode: "set", value: [{ role: "composer", name: "张三" }, { role: "lyricist", name: "李四" }] },
          works: { mode: "set", value: [{ title: "无题", credits: [] }] },
          lyrics: { mode: "null" },
        },
      }),
    );
  });

  it("成员的曲目菜单里没有修正曲目信息", async () => {
    const album = symphonies({ medium_count: 1, track_count: 1 });
    setup({ role: "user", groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 01");
    const [row] = trackRows();
    if (row === undefined) throw new Error("缺少曲目行");
    await userEvent.click(within(row).getByRole("button", { name: "更多操作" }));
    expect(within(screen.getByRole("menu")).queryByRole("menuitem", { name: "修正曲目信息…" })).toBeNull();
  });
});

describe("专辑详情：封面", () => {
  it("有封面：详情页的图片有替代文字并立即加载；失败后显示说明，重新加载换一张新图片", async () => {
    const album = symphonies();
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    const image = await screen.findByRole("img", { name: "《Sample Symphonies》封面" });
    expect(image.getAttribute("src")).toBe("/api/v1/artworks/cover-001.png?size=512");
    expect(image.getAttribute("loading")).toBe("eager");
    fireEvent.load(image);
    expect(document.querySelector('[data-state="loaded"]')).not.toBeNull();

    fireEvent.error(image);
    expect(await screen.findByText("封面无法加载")).toBeTruthy();
    expect(screen.queryByRole("img", { name: "《Sample Symphonies》封面" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "重新加载封面" }));
    const retried = await screen.findByRole("img", { name: "《Sample Symphonies》封面" });
    expect(retried).not.toBe(image);
    expect(retried.getAttribute("src")).toBe("/api/v1/artworks/cover-001.png?size=512");
    expect(screen.queryByText("封面无法加载")).toBeNull();
  });

  it("没有封面：文字版面，名称说明没有封面，不发图片请求", async () => {
    const album = symphonies({ artwork: false });
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    expect(await screen.findByRole("img", { name: "《Sample Symphonies》没有封面" })).toBeTruthy();
    expect(document.querySelector('img[src^="/api/v1/artworks/"]')).toBeNull();
  });
});

describe("专辑详情：多版本", () => {
  /** 三个版本：代表版本 1998 年，其余两个晚几年、多几首曲目。 */
  function multiVersion(overrides: Parameters<typeof albumGroup>[1] = {}) {
    const album = symphonies({ release_count: 3, ...overrides });
    const versions = releaseVersions(album, 3, (version) => ({ year: 2000 + version }));
    return { album, versions };
  }

  function setupMulti(overrides: Parameters<typeof albumGroup>[1] = {}, role: "admin" | "user" = "admin") {
    const { album, versions } = multiVersion(overrides);
    const context = setup({ role, groups: [album] });
    context.catalog.groupDetails.set(album.id, groupDetailOf(album, versions));
    return { ...context, album, versions };
  }

  /** 第 n 个发行的标签；短名以年份开头，三个发行的年份各不相同。 */
  const versionLink = (n: 1 | 2 | 3) => within(screen.getByRole("navigation", { name: "发行" })).getByRole("link", { name: new RegExp(`^${[1998, 2002, 2003][n - 1]} `) });
  const nameOf = (link: HTMLElement) => link.getAttribute("aria-label");

  it("版本导航：每个版本一个链接，看得见的是年份，读屏名另有介质数与曲目数；代表版本是当前版本", async () => {
    const { album } = setupMulti();
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");

    const nav = screen.getByRole("navigation", { name: "发行" });
    const links = within(nav).getAllByRole("link");
    expect(links.map((link) => link.textContent)).toEqual(["1998", "2002", "2003"]);
    expect(links.map(nameOf)).toEqual(["1998 · 2 张介质 · 3 首曲目", "2002 · 2 张介质 · 4 首曲目", "2003 · 2 张介质 · 5 首曲目"]);
    expect(versionLink(1).getAttribute("aria-current")).toBe("page");
    expect(versionLink(2).getAttribute("aria-current")).toBeNull();
    // 有多个版本时，侧栏的区块说明的是“此版本”。
    expect(screen.getByRole("region", { name: "此发行" })).toBeTruthy();
    expect(screen.queryByRole("region", { name: "发行信息" })).toBeNull();
    // 代表版本的链接不带 release 参数，其余的带。
    expect(versionLink(1).getAttribute("href")).toBe(`/albums/${album.id}`);
    expect(versionLink(2).getAttribute("href")).toMatch(/^\/albums\/[0-9a-f-]{36}\?release=[0-9a-f-]{36}$/);
  });

  it("版本链接的读屏名里介质按显示名写：web 写 Digital Media，cd 写 CD；年份已经分得开，看得见的文字里不写", async () => {
    const { album, catalog, versions } = setupMulti();
    const typed = versions.map((version, index) => (index === 0 ? { ...version, media_type: "cd" } : index === 1 ? { ...version, source_type: "web", media_type: null } : version));
    catalog.groupDetails.set(album.id, groupDetailOf(album, typed));
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");
    expect(nameOf(versionLink(1))).toBe("1998 · CD · 2 张介质 · 3 首曲目");
    expect(nameOf(versionLink(2))).toBe("2002 · Digital Media · 2 张介质 · 4 首曲目");
    expect(versionLink(1).textContent).toBe("1998");
  });

  it("年份相同的几个发行用标题区分；年份分得开的不附标题", async () => {
    const { album, catalog, versions } = setupMulti();
    const renamed = versions.map((version, index) => (index === 1 ? { ...version, year: 1998, title: "Sample Symphonies (Remastered)" } : version));
    catalog.groupDetails.set(album.id, groupDetailOf(album, renamed));
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");
    const links = within(screen.getByRole("navigation", { name: "发行" })).getAllByRole("link");
    expect(links.map((link) => link.textContent)).toEqual(["1998 Sample Symphonies", "1998 Sample Symphonies (Remastered)", "2003"]);
    expect(links.map(nameOf)).toEqual(["1998 Sample Symphonies · 2 张介质 · 3 首曲目", "1998 Sample Symphonies (Remastered) · 2 张介质 · 4 首曲目", "2003 · 2 张介质 · 5 首曲目"]);
  });

  it("点另一个版本：地址记录 release，头部、曲目与当前标记换成该版本；点回代表版本，地址不再带 release", async () => {
    const { api, album, versions } = setupMulti();
    const { history } = renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");
    expect(headerFact("曲目")).toBe("3 首");

    await userEvent.click(versionLink(2));
    await waitFor(() => expect(searchOf(history).get("release")).toBe(versions[1]?.id));
    await waitFor(() => expect(headerFact("曲目")).toBe("4 首"));
    expect(headerFact("年份")).toBe("2002");
    expect(versionLink(2).getAttribute("aria-current")).toBe("page");
    expect(versionLink(1).getAttribute("aria-current")).toBeNull();
    await waitFor(() => expect(trackRows()).toHaveLength(4));
    expect(releaseRequests(api).map((request) => request.path)).toEqual([`/api/v1/releases/${versions[0]?.id}`, `/api/v1/releases/${versions[1]?.id}`]);
    expect(groupRequests(api)).toHaveLength(1); // 切换版本不重新读组

    await userEvent.click(versionLink(1));
    await waitFor(() => expect(history.location.search).toBe(""));
    await waitFor(() => expect(headerFact("曲目")).toBe("3 首"));
    expect(versionLink(1).getAttribute("aria-current")).toBe("page");
  });

  it("直接打开带 release 的地址：选中该版本；刷新后仍是它", async () => {
    const { album, versions } = setupMulti();
    const { history } = renderApp({ path: `/albums/${album.id}?release=${versions[2]?.id}` });
    await waitFor(() => expect(headerFact("曲目")).toBe("5 首"));
    expect(headerFact("年份")).toBe("2003");
    expect(versionLink(3).getAttribute("aria-current")).toBe("page");
    expect(searchOf(history).get("release")).toBe(versions[2]?.id);
  });

  it("release 不在本组成员里、或就是代表版本：用替换历史的方式去掉，不新增历史项", async () => {
    const { album, versions } = setupMulti();
    const stranger = "00000000-0000-4000-8000-0000000000ff";
    const { history } = renderApp({ path: `/albums/${album.id}?release=${stranger}` });
    await waitFor(() => expect(history.location.search).toBe(""));
    expect(versionLink(1).getAttribute("aria-current")).toBe("page");
    expect(history.length).toBe(1);
    expect(headerFact("曲目")).toBe("3 首");

    const again = renderApp({ path: `/albums/${album.id}?release=${versions[0]?.id}` });
    await waitFor(() => expect(again.history.location.search).toBe(""));
    expect(again.history.length).toBe(1);
  });

  it("release 大小写不同的 UUID 也认得（统一成小写）", async () => {
    const { album, versions } = setupMulti();
    const upper = (versions[1]?.id ?? "").toUpperCase();
    expect(upper).not.toBe(versions[1]?.id);
    const { history } = renderApp({ path: `/albums/${album.id}?release=${upper}` });
    await waitFor(() => expect(headerFact("曲目")).toBe("4 首"));
    expect(searchOf(history).get("release")).toBe(versions[1]?.id); // 地址里是统一后的小写
    expect(versionLink(2).getAttribute("aria-current")).toBe("page");
  });

  it("组里只剩一个版本时，带着 release 打开：去掉参数，版本导航不出现", async () => {
    const album = symphonies();
    setup({ groups: [album] });
    const other = "00000000-0000-4000-8000-0000000000fe";
    const { history } = renderApp({ path: `/albums/${album.id}?release=${other}` });
    await waitFor(() => expect(history.location.search).toBe(""));
    await screen.findByText("Track 1-01");
    expect(screen.queryByRole("navigation", { name: "发行" })).toBeNull();
  });

  it("成员多于接口列出的 100 个：说明只列出前 100 个", async () => {
    const album = symphonies({ release_count: 150 });
    const { catalog } = setup({ groups: [album] });
    catalog.groupDetails.set(album.id, groupDetailOf(album, releaseVersions(album, 100)));
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");
    expect(screen.getByText("共 150 个发行，此处只列出前 100 个。")).toBeTruthy();
    expect(within(screen.getByRole("navigation", { name: "发行" })).getAllByRole("link")).toHaveLength(100);
  });

  it("切换版本后，“取值来历”回到折叠状态", async () => {
    const { album } = setupMulti();
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");
    await userEvent.click(screen.getByText("取值来历"));
    expect(await screen.findByText(/项一致/)).toBeTruthy();

    await userEvent.click(versionLink(2));
    await waitFor(() => expect(headerFact("曲目")).toBe("4 首"));
    await screen.findByText("Track 2-01");
    expect(screen.queryByText(/项一致/)).toBeNull();
    expect(document.querySelector("details")?.hasAttribute("open")).toBe(false);
  });
});

describe("专辑详情：返回专辑列表", () => {
  it("专辑列表按接口顺序显示代表版本的原样标题，进入详情后返回仍保持顺序", async () => {
    const beach = albumGroup(1, { title: "Beach Boys" });
    const beatles = albumGroup(2, { title: "The Béa!tles" });
    const les = albumGroup(3, { title: "Les amis" });
    const theatre = albumGroup(4, { title: "Theatre" });
    setup({ groups: [beach, beatles, les, theatre] });
    renderApp({ path: "/albums" });

    const cardNames = /^(Beach Boys|The Béa!tles|Les amis|Theatre)/;
    const cardHrefs = () => screen.getAllByRole("link", { name: cardNames }).map((link) => link.getAttribute("href"));
    const expected = [beach, beatles, les, theatre].map((group) => `/albums/${group.id}`);
    await screen.findByRole("link", { name: /^The Béa!tles/ });
    expect(cardHrefs()).toEqual(expected);
    await userEvent.click(screen.getByRole("link", { name: /^The Béa!tles/ }));
    expect(await heading("The Béa!tles")).toBeTruthy();
    await userEvent.click(screen.getByRole("link", { name: "返回专辑列表" }));
    await screen.findByRole("link", { name: /^The Béa!tles/ });
    expect(cardHrefs()).toEqual(expected);
  });

  it("从卡片进入：返回链接带回原来的搜索词、筛选与页码；点它回到那一页", async () => {
    // 每个组都需要关注，筛选后仍有两页，第 2 页存在。
    setup({ groups: albumGroups(120, () => ({ attention_count: 1 })) });
    const { history } = renderApp({ path: "/albums?q=Album&attention=required&page=2" });
    await waitFor(() => expect(screen.getAllByRole("link").some((link) => /^\/albums\/[0-9a-f-]{36}$/.test(link.getAttribute("href") ?? ""))).toBe(true));
    const card = screen.getAllByRole("link").find((link) => /^\/albums\/[0-9a-f-]{36}$/.test(link.getAttribute("href") ?? ""));
    if (card === undefined) throw new Error("没有卡片");
    await userEvent.click(card);

    const back = await screen.findByRole("link", { name: "返回专辑列表" });
    expect(back.getAttribute("href")).toBe("/albums?q=Album&attention=required&page=2");
    await userEvent.click(back);
    await waitFor(() => expect(history.location.pathname).toBe("/albums"));
    expect(history.location.search).toBe("?q=Album&attention=required&page=2");
    expect(await screen.findByRole("region", { name: "“Album”中需要关注的专辑" })).toBeTruthy();
  });

  it("切换版本后返回链接仍然有效", async () => {
    const album = symphonies({ release_count: 2, attention_count: 1 });
    const { catalog } = setup({ groups: [album] });
    catalog.groupDetails.set(album.id, groupDetailOf(album, releaseVersions(album, 2)));
    renderApp({ path: "/albums?attention=required" });
    await userEvent.click(await screen.findByRole("link", { name: /^Sample Symphonies/ }));
    await userEvent.click(await screen.findByRole("link", { name: /^1999 / }));
    await waitFor(() => expect(headerFact("年份")).toBe("1999"));
    expect(screen.getByRole("link", { name: "返回专辑列表" }).getAttribute("href")).toBe("/albums?attention=required");
  });

  it("规范化地址之后返回链接仍然有效", async () => {
    const album = symphonies({ release_count: 2, attention_count: 1 });
    const { catalog } = setup({ groups: [album] });
    catalog.groupDetails.set(album.id, groupDetailOf(album, releaseVersions(album, 2)));
    const { history } = renderApp({ path: "/albums?q=Sample" });
    await userEvent.click(await screen.findByRole("link", { name: /^Sample Symphonies/ }));
    await screen.findByText("Track 1-01");
    // 手工改成不存在的版本：地址被替换，列表参数随之保留。
    history.replace(`${history.location.pathname}?release=00000000-0000-4000-8000-0000000000ff`, history.location.state);
    await waitFor(() => expect(history.location.search).toBe(""));
    expect(screen.getByRole("link", { name: "返回专辑列表" }).getAttribute("href")).toBe("/albums?q=Sample");
  });

  it("直接打开详情：返回链接指向不带参数的列表", async () => {
    const album = symphonies();
    setup({ groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    expect((await screen.findByRole("link", { name: "返回专辑列表" })).getAttribute("href")).toBe("/albums");
  });
});

describe("专辑详情：不存在与失败", () => {
  it("组 ID 不是 UUID：不发请求，直接说专辑不存在", async () => {
    const { api } = setup();
    renderApp({ path: "/albums/not-a-uuid" });
    expect(await heading("专辑不存在")).toBeTruthy();
    expect(screen.getByText("该专辑可能已被移除，或地址不正确。")).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回专辑列表" }).getAttribute("href")).toBe("/albums");
    expect(groupRequests(api)).toHaveLength(0);
    expect(document.title).toBe("专辑不存在 · ROOMusic");
  });

  it("组不存在（404）：专辑不存在，不再请求版本详情", async () => {
    const { api } = setup();
    renderApp({ path: "/albums/00000000-0000-4000-8000-0000000000aa" });
    expect(await heading("专辑不存在")).toBeTruthy();
    expect(groupRequests(api)).toHaveLength(1);
    expect(releaseRequests(api)).toHaveLength(0);
  });

  it("选中的版本在组详情里还是成员，读详情却是 404：就地提示已不可见，可以回到代表版本，导航随之刷新", async () => {
    const album = symphonies({ release_count: 2 });
    const versions = releaseVersions(album, 2);
    const { api, catalog } = setup({ groups: [album] });
    catalog.groupDetails.set(album.id, groupDetailOf(album, versions));
    const gone = versions[1]?.id ?? "";
    catalog.hiddenReleases.add(gone);
    const { history } = renderApp({ path: `/albums/${album.id}?release=${gone}` });

    expect(await screen.findByText("此发行已不存在")).toBeTruthy();
    expect(screen.getByText(/可能已重新扫描/)).toBeTruthy();
    // 页面其余部分仍在：标题、头部与版本导航。
    expect(screen.getByRole("heading", { level: 1, name: "Sample Symphonies" })).toBeTruthy();
    expect(screen.getByRole("navigation", { name: "发行" })).toBeTruthy();
    expect(screen.queryByRole("region", { name: "曲目" })).toBeNull();
    expect(groupRequests(api)).toHaveLength(1);

    await userEvent.click(screen.getByRole("link", { name: "查看代表发行" }));
    await waitFor(() => expect(history.location.search).toBe(""));
    await screen.findByText("Track 1-01");
    expect(screen.queryByText("此发行已不存在")).toBeNull();
    // 点链接让组详情过期并重新读取，版本导航随之刷新。
    await waitFor(() => expect(groupRequests(api)).toHaveLength(2));
  });

  it("代表版本本身不可见：提示刷新，刷新后重新读取", async () => {
    const album = symphonies();
    const { api, catalog } = setup({ groups: [album] });
    catalog.hiddenReleases.add(album.representative.id);
    renderApp({ path: `/albums/${album.id}` });
    expect(await screen.findByText("此发行已不存在")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "查看代表发行" })).toBeNull();

    catalog.hiddenReleases.clear();
    await userEvent.click(screen.getByRole("button", { name: "刷新" }));
    expect(await screen.findByText("Track 1-01")).toBeTruthy();
    expect(screen.queryByText("此发行已不存在")).toBeNull();
    expect(groupRequests(api).length).toBeGreaterThanOrEqual(2);
  });

  it("组详情读取失败（503）：错误（不显示请求 ID）与重试，重试成功后显示专辑", async () => {
    const album = symphonies();
    const { catalog } = setup({ groups: [album] });
    catalog.groupFailure = sampleResponse("errors/database-unavailable");
    renderApp({ path: `/albums/${album.id}` });
    // 503 会被自动重试（最多 2 次，带退避），耗尽后才显示错误。
    const alert = await screen.findByRole("alert", {}, { timeout: 8000 });
    expect(within(alert).queryByText(/请求 ID/)).toBeNull();

    catalog.groupFailure = null;
    await userEvent.click(within(alert).getByRole("button", { name: "重试" }));
    expect(await heading("Sample Symphonies")).toBeTruthy();
    await screen.findByText("Track 1-01");
    expect(screen.queryByRole("alert")).toBeNull();
  }, 15_000);

  it("版本详情读取失败（503）：头部仍在，曲目区显示错误与重试", async () => {
    const album = symphonies();
    const { catalog } = setup({ groups: [album] });
    catalog.releaseFailure = sampleResponse("errors/database-unavailable");
    renderApp({ path: `/albums/${album.id}` });
    const alert = await screen.findByRole("alert", {}, { timeout: 8000 });
    expect(screen.getByRole("heading", { level: 1, name: "Sample Symphonies" })).toBeTruthy();
    expect(headerFact("曲目")).toBe("3 首");
    expect(screen.queryByText("Track 1-01")).toBeNull();

    catalog.releaseFailure = null;
    await userEvent.click(within(alert).getByRole("button", { name: "重试" }));
    expect(await screen.findByText("Track 1-01")).toBeTruthy();
  }, 15_000);

  it("会话失效（401）：进入会话恢复，回到登录页", async () => {
    const album = symphonies();
    const { catalog } = setup({ groups: [album] });
    catalog.groupFailure = sampleResponse("errors/unauthorized");
    const { history } = renderApp({ path: `/albums/${album.id}` });
    await waitFor(() => expect(history.location.pathname).toBe("/login"));
  });
});

describe("专辑详情：外部识别", () => {
  const matchPath = (releaseId: string) => `/api/v1/admin/curation/releases/${releaseId}/match-results`;

  it.each(["admin", "user"] as const)("没有外部识别记录时隐藏区块，%s 的读取遵守角色权限", async (role) => {
    const album = symphonies();
    const { api } = setup({ role, groups: [album] });
    const path = matchPath(album.representative.id);
    if (role === "admin") api.on("GET", path, () => jsonResponse(200, matchResultsFixture([])));
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");

    await waitFor(() => expect(api.requestsTo("GET", path)).toHaveLength(role === "admin" ? 1 : 0));
    expect(screen.queryByText("外部识别")).toBeNull();
    expect(api.requestsTo("POST", /^\/api\/v1\/admin\/curation\/releases\/[^/]+\/recheck$/)).toHaveLength(0);
  });

  it("已匹配且没有发行摘要时显示原来的结论行", async () => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    const { release_summary: _summary, ...matched } = matchedMusicBrainz();
    api.on("GET", matchPath(album.representative.id), () => jsonResponse(200, matchResultsFixture([matched])));

    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await user.click(await screen.findByText("外部识别"));
    const row = (await screen.findByText("已匹配")).closest("li");
    if (row === null) throw new Error("缺少已匹配的来源行");
    expect(within(row).getByText("MusicBrainz")).toBeTruthy();
    expect(within(row).queryByRole("link")).toBeNull();
    expect(screen.queryByRole("button", { name: "重新查询" })).toBeNull();
  });

  it.each([true, false])("有发行摘要时显示对应发行与标签，碟曲数一致=%s", async (sameCounts) => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    const matched = matchedMusicBrainz();
    if (matched?.release_summary === undefined) throw new Error("缺少对应发行摘要");
    const summary = { ...matched.release_summary, country: "GB", local_disc_count: sameCounts ? 1 : 2, local_track_count: sameCounts ? 1 : 3 };
    api.on("GET", matchPath(album.representative.id), () => jsonResponse(200, matchResultsFixture([{ ...matched, release_summary: summary }], true)));

    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await user.click(await screen.findByText("外部识别"));
    const link = await screen.findByRole("link", { name: /Album A.*MusicBrainz/ });
    const row = link.closest("li");
    if (row === null) throw new Error("缺少对应发行行");
    const match = within(row);
    expect(link.getAttribute("href")).toBe(`https://musicbrainz.org/release/${matched.release_summary.external_id}`);
    expect(match.getByText("Artist A")).toBeTruthy();
    expect(match.getByLabelText("厂牌：唱片社")).toBeTruthy();
    expect(match.getByLabelText("发行日期 2020-03-01：2020")).toBeTruthy();
    expect(match.getByLabelText(/^地区：/).textContent).toBe("英国");
    expect(match.getByLabelText(/^匹配依据：/)).toBeTruthy();
    const counts = match.getByLabelText(sameCounts ? "与本地的碟数、曲目数一致：1 碟 1 首" : "本地为 2 碟 3 首：1 碟 1 首");
    expect(counts.querySelector("svg") !== null).toBe(sameCounts);
    expect(match.getByText(formatDateTime(matched.checked_at ?? ""))).toBeTruthy();
    expect(match.getByRole("button", { name: "重新查询" })).toBeTruthy();
    expect(match.queryByText(/放宽匹配|根据模型线索找到/)).toBeNull();
  });

  it("放宽规则和模型线索写进对应发行的标签与提示", async () => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    const match = { ...matchedMusicBrainz(), accepted_differences: ["barcode_mismatch"], found_via_hint: true };
    api.on("GET", matchPath(album.representative.id), () => jsonResponse(200, matchResultsFixture([match])));

    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await user.click(await screen.findByText("外部识别"));
    expect(await screen.findByLabelText(/接受的差异：.*：放宽匹配/)).toBeTruthy();
    expect(screen.getByLabelText(/匹配仍按规则核对：根据模型线索找到/)).toBeTruthy();
  });

  it("按文件编号产生的冲突行包含路线的读屏文字", async () => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    const match: ReleaseMatchResultDTO = { ...unmatchedResult("plugin:synthetic"), status: "conflict", route: "file_id", conflicts: ["track_count"] };
    api.on("GET", matchPath(album.representative.id), () => jsonResponse(200, matchResultsFixture([match])));

    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await user.click(await screen.findByText("外部识别"));
    const row = (await screen.findByText("有冲突")).closest("li");
    if (row === null) throw new Error("缺少冲突来源行");
    expect(within(row).getByLabelText("按文件中的编号查找：按文件编号")).toBeTruthy();
  });

  it("按文件编号匹配的发行摘要显示文件编号标签", async () => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    const match: ReleaseMatchResultDTO = { ...matchedMusicBrainz(), source: "plugin:synthetic", route: "file_id" };
    const summary = match.release_summary;
    if (summary === undefined) throw new Error("缺少插件发行摘要");
    api.on("GET", matchPath(album.representative.id), () => jsonResponse(200, matchResultsFixture([{ ...match, release_summary: { ...summary, method: "file_id" } }])));

    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await user.click(await screen.findByText("外部识别", {}, { timeout: 8000 }));
    const tag = await screen.findByLabelText("匹配依据：文件编号");
    expect(tag.textContent).toBe("文件编号");
  });

  it("在外部识别的冲突来源行列出供挑选的候选并允许重新查询", async () => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    const { next } = seedMatches(curationDataOf(), catalogDataOf());
    api.on("GET", matchPath(album.representative.id), () => jsonResponse(200, matchResultsFixture([next.result], true)));
    const recheck = `/api/v1/admin/curation/releases/${album.representative.id}/recheck`;
    api.on("POST", recheck, () => new Response(null, { status: 202, headers: { "Content-Length": "0" } }));

    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await user.click(await screen.findByText("外部识别"));
    const source = await screen.findByText("有冲突");
    const row = source.closest("li");
    if (row === null) throw new Error("缺少冲突来源行");
    expect(within(row).getByText("MusicBrainz")).toBeTruthy();
    for (const candidate of next.result.candidates) {
      expect(within(row).getByRole("button", { name: `选择此候选：${candidate.title}` })).toBeTruthy();
    }
    await user.click(within(row).getByRole("button", { name: "重新查询" }));
    expect(await within(row).findByRole("button", { name: "已加入重新查询队列" })).toHaveProperty("disabled", true);
    expect(api.requestsTo("POST", recheck)).toHaveLength(1);
  });

  it("搁置发行没有来源结果时仍可重新查询", async () => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    api.on("GET", matchPath(album.representative.id), () => jsonResponse(200, matchResultsFixture([], true)));
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });

    await user.click(await screen.findByText("外部识别"));
    expect(screen.getByRole("button", { name: "重新查询" })).toHaveProperty("disabled", false);
  });

  it("还没有结论的来源写明状态、原因和下次时间，“重新查询”只在它这一行", async () => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    const failed = failedLookup({ source: "acoustid", source_name: "AcoustID" });
    const plugin: ReleaseMatchResultDTO = { ...unmatchedResult("plugin:synthetic"), source_name: "合成唱片档案" };
    api.on("GET", matchPath(album.representative.id), () => jsonResponse(200, matchResultsFixture([plugin], true, failed)));
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });

    const title = await screen.findByText("外部识别");
    expect(screen.getByText("（MusicBrainz 查询出错，合成唱片档案 未匹配）")).toBeTruthy();
    await user.click(title);
    const row = (await screen.findByText("查询出错")).closest("li");
    if (row === null) throw new Error("缺少查询出错的来源行");
    expect(within(row).getByText("MusicBrainz")).toBeTruthy();
    expect(within(row).getByText(`AcoustID 返回的内容无效 · ${formatUpcomingTime(failed.retry_at ?? "")} 重试`)).toBeTruthy();
    expect(within(row).getByText(formatDateTime(failed.failed_at ?? ""))).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "重新查询" })).toEqual([within(row).getByRole("button", { name: "重新查询" })]);
  });

  it("重新查询出错时，已匹配的来源仍写对应的发行", async () => {
    const album = symphonies();
    const { api } = setup({ groups: [album] });
    api.on("GET", matchPath(album.representative.id), () => jsonResponse(200, matchResultsFixture([matchedMusicBrainz()], true, failedLookup())));
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });

    await user.click(await screen.findByText("外部识别"));
    expect(await screen.findByRole("link", { name: /Album A.*MusicBrainz/ })).toBeTruthy();
    expect(screen.queryByText("查询出错")).toBeNull();
  });

  it("采用按钮在曲名对照行里，专辑标题的不可采用写法没有按钮", async () => {
    const album = symphonies();
    const id = album.representative.id;
    const { api, catalog } = setup({ groups: [album] });
    const fixture = decodeReleaseDetail(sampleBody("releases/match-names"));
    const adoptable = fixture.musicbrainz_names.find((name) => name.can_adopt);
    if (adoptable === undefined) throw new Error("缺少可采用的曲名样本");
    const names = [adoptable, {
      ...adoptable, target_type: "release" as const, target_id: id,
      effective_value: "本地专辑名", local_value: "本地专辑名", musicbrainz_value: "外部专辑名", can_adopt: false,
    }];
    catalog.releases.set(id, releaseDetailOf(album.representative, {
      musicbrainz_names: names,
      provenance: names.map((name) => ({
        field: name.field, ...(name.target_type === "track" ? { track_id: name.target_id } : {}),
        layer: "scan", value: name.local_value,
        overridden: [{ layer: "external", source: "musicbrainz", value: name.musicbrainz_value, valid: true }],
      })),
    }));
    const path = `/api/v1/admin/curation/releases/${id}/adopt-name`;
    api.on("POST", path, () => jsonResponse(200, { operation_id: adoptable.basis_operation_id }));

    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await user.click(await screen.findByText("取值来历"));
    const [release, track] = within(await screen.findByRole("list", { name: "与外部信息不同的字段" })).getAllByRole("listitem");
    if (release === undefined || track === undefined) throw new Error("缺少专辑与曲目的对照行");
    expect(release.textContent).toContain("本地专辑名");
    expect(release.textContent).toContain("外部专辑名");
    expect(within(release).queryByRole("button", { name: /采用/ })).toBeNull();
    expect(track.textContent).toContain(adoptable.local_value);
    expect(track.textContent).toContain(adoptable.musicbrainz_value);
    await user.click(within(track).getByRole("button", { name: "采用MusicBrainz的写法" }));
    const requests = api.requestsTo("POST", path);
    expect(requests.map(({ body }) => body)).toEqual([{
      target_id: adoptable.target_id,
      field: adoptable.field,
      basis_operation_id: adoptable.basis_operation_id,
      expected_revision: adoptable.revision,
    }]);
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/);
  });

  it("折叠时显示来源摘要，展开后读出各行详情，普通未匹配可请求重查", async () => {
    const album = symphonies();
    const id = album.representative.id;
    const { api } = setup({ groups: [album] });
    const user = userEvent.setup();
    const checkedAt = "2026-01-05T08:30:00Z";
    const queried = { ...unmatchedResult("musicbrainz"), checked_at: checkedAt };
    const results: ReleaseMatchResultDTO[] = [
      { ...queried, source: "musicbrainz", status: "unmatched" },
      { ...queried, source: "acoustid", status: "unmatched", reason: "candidates_revoked" },
      { ...queried, source: "coverartarchive", status: "matched", checked_at: null },
      { ...queried, source: "lrclib", status: "conflict", conflicts: ["track_count"], candidates: [], snapshot_id: null, selection: null },
    ];
    const recheck = `/api/v1/admin/curation/releases/${id}/recheck`;
    api.on("GET", matchPath(id), () => jsonResponse(200, matchResultsFixture(results, true)));
    api.on("POST", recheck, () => new Response(null, { status: 202, headers: { "Content-Length": "0" } }));

    renderApp({ path: `/albums/${album.id}` });
    const title = await screen.findByText("外部识别");
    const disclosure = title.closest("details");
    if (disclosure === null) throw new Error("外部识别缺少折叠区块");
    const block = within(disclosure);
    expect(block.getByText("（MusicBrainz 未匹配，AcoustID 未匹配，Cover Art Archive 已匹配，LRCLIB 有冲突）")).toBeTruthy();
    expect(block.queryByRole("list")).toBeNull();
    await user.click(title);

    const rows = Array.from((await block.findByRole("list", { name: "各来源的识别结果" })).children).filter((row): row is HTMLElement => row instanceof HTMLElement);
    expect(rows).toHaveLength(4);
    const [musicbrainz, revoked, matched, conflict] = rows.map((row) => within(row));
    if (musicbrainz === undefined || revoked === undefined || matched === undefined || conflict === undefined) {
      throw new Error("外部识别缺少来源结果行");
    }
    expect(musicbrainz.getByText("未匹配")).toBeTruthy();
    expect(musicbrainz.getByText("MusicBrainz")).toBeTruthy();
    expect(musicbrainz.getByText(formatDateTime(checkedAt))).toBeTruthy();
    expect(revoked.getByText("未匹配")).toBeTruthy();
    expect(revoked.getByText("AcoustID")).toBeTruthy();
    expect(revoked.getByText(/候选已撤销/).closest('[aria-hidden="true"]')).toBeNull();
    expect(matched.getByText("已匹配")).toBeTruthy();
    expect(matched.getByText("Cover Art Archive")).toBeTruthy();
    expect(conflict.getByText("有冲突")).toBeTruthy();
    expect(conflict.getByText("LRCLIB")).toBeTruthy();
    expect(conflict.getByLabelText("冲突：曲数不同")).toBeTruthy();
    for (const row of [revoked, matched, conflict]) expect(row.queryByRole("button")).toBeNull();

    await user.click(musicbrainz.getByRole("button", { name: "重新查询" }));
    expect(await musicbrainz.findByRole("button", { name: "已加入重新查询队列" })).toHaveProperty("disabled", true);
    const requests = api.requestsTo("POST", recheck);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.body).toBeUndefined();
  });
});

describe("专辑详情：取值来历", () => {
  const compareList = () => screen.findByRole("list", { name: "与外部信息不同的字段" });

  it("成员默认看到折叠区块，展开后只列差异、没有出处入口，收起后卸载内容", async () => {
    const album = symphonies();
    const { api, catalog } = setup({ role: "user", groups: [album] });
    const release = seedEvidenceComparison(catalog, album.representative);
    renderApp({ path: `/albums/${album.id}` });
    const summary = await screen.findByText("取值来历");
    expect(summary.closest("details")?.hasAttribute("open")).toBe(false);
    expect(screen.queryByRole("list", { name: "与外部信息不同的字段" })).toBeNull();

    await userEvent.click(summary);
    const list = within(await compareList());
    expect(list.getByRole("listitem").textContent).toContain("专辑艺人");
    expect(screen.getByText(`${release.provenance.length - 1} 项一致`)).toBeTruthy();
    expect(list.queryByRole("button", { name: /出处|采用/ })).toBeNull();
    expect(evidenceRequests(api)).toHaveLength(0);

    await userEvent.click(summary);
    expect(screen.queryByRole("list", { name: "与外部信息不同的字段" })).toBeNull();
  });

  it("显示模型修正、拒用原因与补上的字段，忽略过期值", async () => {
    const album = symphonies();
    const { catalog } = setup({ role: "user", groups: [album] });
    catalog.releases.set(album.representative.id, releaseDetailOf(album.representative, {
      provenance: [
        { field: "edition", layer: "model", value: "Live Piano Session II", overridden: [{ layer: "scan", value: "Piano Session", valid: true }] },
        { field: "label", layer: "external", source: "musicbrainz", value: "Sample Records", overridden: [{ layer: "model", value: "Old Label", valid: false, reason: "stale" }] },
        { field: "album_types", layer: "external", source: "musicbrainz", value: ["Album"], overridden: [{ layer: "scan", value: "?", valid: false, reason: "invalid_value" }] },
      ],
    }));
    renderApp({ path: `/albums/${album.id}` });
    await userEvent.click(await screen.findByText("取值来历"));
    const list = within(await compareList());
    expect(list.getByRole("img", { name: "模型修正" })).toBeTruthy();
    expect(list.getByText("值的格式无效")).toBeTruthy();
    expect(screen.getByLabelText("厂牌：Sample Records，来自MusicBrainz")).toBeTruthy();
    expect(screen.queryByText(/Old Label/)).toBeNull();
  });

  function setupSource() {
    const album = symphonies();
    const context = setup({ groups: [album] });
    seedEvidenceComparison(context.catalog, album.representative);
    return { album, ...context };
  }

  async function openSource() {
    await userEvent.click(await screen.findByText("取值来历"));
    const button = await screen.findByRole("button", { name: "专辑艺人的出处" });
    await userEvent.click(button);
    const dialog = within(await screen.findByRole("dialog", { name: "专辑艺人的出处" }));
    return { button, dialog };
  }

  it("管理员点出处才发请求，显示扫描标签、文件数与规则，关闭重开共用缓存", async () => {
    const { album, api } = setupSource();
    renderApp({ path: `/albums/${album.id}` });
    expect(screen.queryByRole("button", { name: /出处/ })).toBeNull();
    await userEvent.click(await screen.findByText("取值来历"));
    const button = await screen.findByRole("button", { name: "专辑艺人的出处" });
    expect(evidenceRequests(api)).toHaveLength(0);

    await userEvent.click(button);
    const dialog = within(await screen.findByRole("dialog", { name: "专辑艺人的出处" }));
    expect(await dialog.findByText("音频标签")).toBeTruthy();
    expect(dialog.getByText("ALBUMARTIST")).toBeTruthy();
    expect(dialog.getByText("3 个文件")).toBeTruthy();
    expect(dialog.getByText("majority_v1")).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    expect(document.activeElement).toBe(button);
    expect(screen.queryByRole("dialog")).toBeNull();
    await userEvent.click(button);
    expect(await screen.findByText("3 个文件")).toBeTruthy();
    expect(evidenceRequests(api).map((request) => request.path)).toEqual([`/api/v1/releases/${album.representative.id}/evidence`]);
  });

  it("出处读取时显示占位并保持触发按钮的焦点", async () => {
    const { album, api } = setupSource();
    let finish!: (response: Response) => void;
    const gate = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    api.on("GET", `/api/v1/releases/${album.representative.id}/evidence`, () => gate);
    renderApp({ path: `/albums/${album.id}` });
    const { button, dialog } = await openSource();
    expect(button.getAttribute("aria-expanded")).toBe("true");
    expect(document.activeElement).toBe(button);
    expect(dialog.getByText("正在加载出处…")).toBeTruthy();
    finish(sampleResponse("errors/not-found-release"));
    expect(await dialog.findByRole("alert")).toBeTruthy();
  });

  it("依据被截断时说明只显示部分，并保留已返回的字段出处", async () => {
    const { album, catalog } = setupSource();
    catalog.evidence.set(album.representative.id, releaseEvidenceOf(album.representative, { truncated: true }));
    renderApp({ path: `/albums/${album.id}` });
    const { dialog } = await openSource();
    expect(await dialog.findByText("3 个文件")).toBeTruthy();
    expect(dialog.getByText("依据过长，只显示前面部分。")).toBeTruthy();
  });

  it("浮层保留有效模型的文件和原文、程序的规则，省略过期层", async () => {
    const { album, catalog } = setupSource();
    catalog.evidence.set(album.representative.id, releaseEvidenceOf(album.representative, {
      fields: [
        { field: "album_artist", layer: "model", value: "Sample Orchestra", valid: true, shown: true, evidence: { model: "sample-model", sources: [{ path: "a/01.flac", tag: "ALBUMARTIST", quote: "Sample Orchestra" }] } },
        { field: "album_artist", layer: "program", value: "Sample Orchestra", valid: true, shown: false, evidence: { description: "从曲目署名推断", inputs: [{ field: "artist", layer: "scan", value: "Sample Orchestra" }] } },
        { field: "album_artist", layer: "scan", value: "Stale", valid: false, shown: false, reason: "stale", evidence: { path: "stale.flac" } },
      ],
    }));
    renderApp({ path: `/albums/${album.id}` });
    const { dialog } = await openSource();
    expect(await dialog.findByText("sample-model")).toBeTruthy();
    expect(dialog.getByText("a/01.flac")).toBeTruthy();
    expect(dialog.getByText("Sample Orchestra")).toBeTruthy();
    expect(dialog.getByText("从曲目署名推断")).toBeTruthy();
    expect(dialog.queryByText("stale.flac")).toBeNull();
  });

  it("没有该字段的出处时就地说明", async () => {
    const { album, catalog } = setupSource();
    catalog.evidence.set(album.representative.id, releaseEvidenceOf(album.representative, { fields: [], grouping: null }));
    renderApp({ path: `/albums/${album.id}` });
    const { dialog } = await openSource();
    expect(await dialog.findByText("没有记录出处。")).toBeTruthy();
  });

  it.each([
    ["403", "errors/forbidden", "你没有权限查看出处。"],
    ["404", "errors/not-found-release", "此发行已不存在，可能已重新扫描。"],
  ])("出处 %s 就地提示，关闭重开可以重新读取", async (_status, sample, message) => {
    const { album, catalog } = setupSource();
    catalog.evidenceFailure = sampleResponse(sample);
    renderApp({ path: `/albums/${album.id}` });
    const { button, dialog } = await openSource();
    expect((await dialog.findByRole("alert")).textContent).toContain(message);
    expect(await compareList()).toBeTruthy();
    expect(screen.getByText("Track 1-01")).toBeTruthy();
    catalog.evidenceFailure = null;
    await userEvent.click(button);
    await userEvent.click(button);
    const reopened = within(await screen.findByRole("dialog", { name: "专辑艺人的出处" }));
    expect(await reopened.findByText("3 个文件")).toBeTruthy();
    expect(reopened.queryByRole("alert")).toBeNull();
  });

  it("出处 503 就地提示且不显示请求 ID", async () => {
    const { album, catalog } = setupSource();
    catalog.evidenceFailure = sampleResponse("errors/database-unavailable");
    const { runtime } = renderApp({ path: `/albums/${album.id}` });
    runtime.queryClient.setDefaultOptions({ queries: { retry: false } });
    const { dialog } = await openSource();
    const alert = await dialog.findByRole("alert");
    expect(within(alert).queryByText(/请求 ID/)).toBeNull();
    expect(await compareList()).toBeTruthy();
  });

  it("需要关注的版本：头部有标签，“查看取值来历”展开页面底部的那个区块并把焦点放上去；没有需要关注的版本没有这个标签", async () => {
    const attention = symphonies({ attention_count: 2 });
    setup({ groups: [attention] });
    const { view } = renderApp({ path: `/albums/${attention.id}` });
    await screen.findByText("Track 1-01");
    expect(screen.getByText("需要关注")).toBeTruthy();
    const summary = screen.getByText("取值来历").closest("summary");
    const details = summary?.parentElement;
    expect(details instanceof HTMLDetailsElement && details.open).toBe(false);
    const scroll = vi.fn();
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scroll;
    try {
      await userEvent.click(screen.getByRole("button", { name: "查看取值来历" }));
    } finally {
      Element.prototype.scrollIntoView = original;
    }
    expect(details instanceof HTMLDetailsElement && details.open).toBe(true);
    expect(scroll).toHaveBeenCalled();
    expect(document.activeElement).toBe(summary);
    view.unmount();

    const calm = symphonies();
    setup({ groups: [calm] });
    renderApp({ path: `/albums/${calm.id}` });
    await screen.findByText("Track 1-01");
    expect(screen.queryByText("需要关注")).toBeNull();
  });

  it("词表之外的取值原样显示，不会让页面出错；已知取值显示中文名", async () => {
    const album = symphonies();
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(
      album.representative.id,
      releaseDetailOf(album.representative, {
        provenance: [
          { field: "year", layer: "scan", value: 1998, overridden: [{ layer: "external", source: "musicbrainz", value: 2000, valid: true }] },
          { field: "new_field", layer: "scan", value: "x", overridden: [{ layer: "external", source: "future_source", value: "z", valid: true }, { layer: "model", value: "y", valid: false, reason: "new_reason" }] },
        ],
        credits: [
          { role: "unknown_role", name: "Someone Else" },
          { role: "lyricist", name: "Sample Lyricist" },
          { role: "arranger", name: "Sample Arranger" },
        ],
      }),
    );
    renderApp({ path: `/albums/${album.id}` });
    await screen.findByText("Track 1-01");
    await userEvent.click(screen.getByText("取值来历"));
    const rows = within(await compareList());
    expect(rows.getByText("年份")).toBeTruthy();
    expect(rows.getByText("new_field")).toBeTruthy();
    expect(rows.getByText("future_source")).toBeTruthy();
    const credits = within(screen.getByRole("region", { name: "制作人员" }));
    expect(credits.queryByText("专辑艺人")).toBeNull();
    expect(credits.getByText("unknown_role").nextElementSibling?.textContent).toBe("Someone Else");
    expect(credits.getByText("作词").nextElementSibling?.textContent).toBe("Sample Lyricist");
    expect(credits.getByText("编曲").nextElementSibling?.textContent).toBe("Sample Arranger");
  });
});

describe("样本数据", () => {
  it("后端样本里的双碟发行版本可以直接显示", async () => {
    const release = decodeReleaseDetail(sampleBody("releases/get"));
    const album = albumGroup(1, { title: release.title, artist: release.artist, album_artist: release.album_artist ?? release.artist, year: release.year, medium_count: release.medium_count, track_count: release.track_count });
    const { catalog } = setup({ groups: [album] });
    catalog.releases.set(album.representative.id, { ...release, id: album.representative.id });
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    await screen.findByText("Allegro");
    expect(trackRows().map((row) => row.querySelector("p")?.textContent)).toEqual(["Allegro", "Andante", "Finale"]);
    expect(screen.getByRole("region", { name: /^第 1 张/ })).toBeTruthy();
    expect(screen.getByRole("region", { name: /^第 2 张/ })).toBeTruthy();
    // 曲目艺人在独立栏目里，第二首与专辑艺人不同。
    expect(trackRows()[1]?.querySelector('p[title="Sample Soloist"]')?.textContent).toBe("艺人：Sample Soloist");
    expect(trackRows()[0]?.querySelector('p[title="Sample Orchestra"]')?.textContent).toBe("艺人：Sample Orchestra");
    // 样本里三首的署名相同：页头列一次，曲目行不再重复。
    expect(sharedCreditsText()).toBe("全部曲目：作词： Sample Lyricist；作曲： Sample Composer；编曲： Sample Arranger；指挥： Sample Conductor；小提琴： Sample Soloist");
    for (const row of trackRows()) expect(row.textContent).not.toContain("Sample Lyricist");
  });
});
