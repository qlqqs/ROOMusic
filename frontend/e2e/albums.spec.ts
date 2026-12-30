import { axeViolations, expectNoHorizontalOverflow } from "./support/checks";
import type { Locator, Page } from "@playwright/test";
import { albumGroup, albumGroups, seedEvidenceComparison } from "../src/test/catalog-data";
import { LONG_TITLE, multiVersionGroup, seedVersions } from "./support/albums-data";
import { expect, test } from "./support/fixtures";
import { heading } from "./support/locators";

// 专辑的浏览器冒烟：列表的搜索、筛选、翻页的地址与结果保持一致，封面的几种状态，空库说明；
// 详情的头部与曲目、版本切换、取值来历的权限、封面重新加载、版本已不可见。

/** 卡片就是指向专辑详情的链接。 */
const cards = (page: Page) => page.locator('a[href^="/albums/"]');
const searchBox = (page: Page) => page.getByRole("textbox", { name: "筛选专辑" });
const attention = (page: Page) => page.getByRole("button", { name: "需要关注" });
const pager = (page: Page) => page.getByRole("navigation", { name: "专辑分页" });

async function loadCovers(covers: Locator) {
  for (const cover of await covers.all()) {
    await cover.scrollIntoViewIfNeeded();
    await expect(cover).toHaveJSProperty("complete", true);
    expect(await cover.evaluate((image: HTMLImageElement) => image.naturalWidth)).toBeGreaterThan(0);
  }
}

/** 120 个专辑，每第 10 个需要关注：三页，筛选后 12 个。 */
const manyGroups = () => albumGroups(120, (index) => ({ attention_count: index % 10 === 0 ? 1 : 0 }));

test.describe("专辑列表", () => {
  test("筛选、需要关注、清除与翻页：地址、结果与分页一致；一次输入只占一条历史；后退、前进与刷新还原；页码超出末页时替换为末页", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.groups = manyGroups();
    await page.goto("/albums");
    await expect(heading(page, "专辑")).toBeVisible();
    await expect(cards(page)).toHaveCount(48);
    await expect(page.getByText("共 120 张专辑")).toBeVisible();
    await expect(pager(page).locator('[aria-current="page"]')).toContainText("第 1 / 3 页");

    // 即时筛选：分两次停顿输入，地址跟着变，没有提交按钮。
    await searchBox(page).pressSequentially("Album 0");
    await expect(page).toHaveURL(/\/albums\?q=Album(\+|%20)0$/);
    await searchBox(page).pressSequentially("7");
    await expect(page).toHaveURL(/\/albums\?q=Album(\+|%20)07$/);
    await expect(cards(page)).toHaveCount(10);
    await expect(page.getByRole("region", { name: "“Album 07”的筛选结果" })).toBeVisible();
    await expect(page.getByText("找到 10 张专辑")).toBeVisible();
    // 一次输入过程只占一条历史：后退回到输入前的列表，前进回到最后的筛选词。
    await page.goBack();
    await expect(page).toHaveURL(/\/albums$/);
    await expect(cards(page)).toHaveCount(48);
    await expect(searchBox(page)).toHaveValue("");
    await page.goForward();
    await expect(page).toHaveURL(/\/albums\?q=Album(\+|%20)07$/);
    await expect(searchBox(page)).toHaveValue("Album 07");

    // 需要关注：立即生效，与筛选词组合。
    await expect(attention(page)).toHaveAttribute("aria-pressed", "false");
    await attention(page).click();
    await expect(page).toHaveURL(/attention=required/);
    await expect(attention(page)).toHaveAttribute("aria-pressed", "true");
    await expect(cards(page)).toHaveCount(1);
    await expect(page.getByRole("region", { name: "“Album 07”中需要关注的专辑" })).toBeVisible();

    // 框内的 × 清除筛选词，保留需要关注；再取消需要关注。
    await page.getByRole("button", { name: "清除筛选" }).click();
    await expect(page).toHaveURL(/\/albums\?attention=required$/);
    await expect(cards(page)).toHaveCount(12);
    await expect(searchBox(page)).toBeFocused();
    await attention(page).click();
    await expect(page).toHaveURL(/\/albums$/);
    await expect(cards(page)).toHaveCount(48);

    // 翻页写进地址；后退、前进与刷新都还原对应的页。
    await pager(page).getByRole("link", { name: "下一页" }).click();
    await expect(page).toHaveURL(/\/albums\?page=2$/);
    await expect(pager(page).locator('[aria-current="page"]')).toContainText("第 2 / 3 页");
    await expect(cards(page).first()).toContainText("Album 049");
    await page.goBack();
    await expect(page).toHaveURL(/\/albums$/);
    await expect(pager(page).locator('[aria-current="page"]')).toContainText("第 1 / 3 页");
    await page.goForward();
    await page.reload();
    await expect(pager(page).locator('[aria-current="page"]')).toContainText("第 2 / 3 页");

    // 超出末页：替换为末页，后退不会回到越界的页码。
    await page.goto("/albums?page=99");
    await expect(page).toHaveURL(/\/albums\?page=3$/);
    await expect(cards(page)).toHaveCount(24);
  });

  test("卡片封面上的播放键：平时透明且不接收点击，悬停卡片或键盘聚焦时出现在封面右下角", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    mock.groups = albumGroups(3);
    await page.goto("/albums");
    await expect(cards(page)).toHaveCount(3);
    const play = page.getByRole("button", { name: "播放《Album 001》", exact: true });
    // 不悬停时看不见、点不到（pointer-events: none）。
    await page.mouse.move(0, 0);
    await expect(play).toHaveCSS("opacity", "0");
    await expect(play).toHaveCSS("pointer-events", "none");
    // 悬停卡片：出现在封面右下角，盖在封面上。
    await cards(page).first().hover();
    await expect(play).toHaveCSS("opacity", "1");
    const cover = await cards(page).first().locator("[data-variant='card']").boundingBox();
    const button = await play.boundingBox();
    if (cover === null || button === null) throw new Error("封面或播放键不可见");
    expect(button.x + button.width).toBeLessThanOrEqual(cover.x + cover.width + 0.5);
    expect(button.y + button.height).toBeLessThanOrEqual(cover.y + cover.width + 0.5);
    expect(button.x).toBeGreaterThan(cover.x + cover.width / 2);
    expect(button.y).toBeGreaterThan(cover.y + cover.width / 2);
    // 按下之后的播放（读代表版本、替换队列）由 album-card-play 的组件测试覆盖：受控后端没有音频流。
    // 键盘：Tab 到卡片之后是它的播放键，聚焦时看得见。
    await page.mouse.move(0, 0);
    await cards(page).nth(1).focus();
    await page.keyboard.press("Tab");
    const second = page.getByRole("button", { name: "播放《Album 002》", exact: true });
    await expect(second).toBeFocused();
    await expect(second).toHaveCSS("opacity", "1");
  });

  test("翻页后结果顶部回到视野并获得焦点，键盘接着就是第一张卡片", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.groups = manyGroups();
    await page.goto("/albums");
    await expect(cards(page)).toHaveCount(48);
    // 页码链接在结果的下面：先滚到底，再翻页。
    await page.locator("#main").evaluate((main) => main.scrollTo(0, main.scrollHeight));
    await pager(page).getByRole("link", { name: "下一页" }).click();
    await expect(pager(page).locator('[aria-current="page"]')).toContainText("第 2 / 3 页");
    await expect(cards(page).first()).toContainText("Album 049");

    const resultsHeading = page.getByRole("heading", { level: 2, name: "全部专辑" });
    await expect(resultsHeading).toBeFocused();
    await expect(resultsHeading).toBeInViewport();
    await expect(cards(page).first()).toBeInViewport();
    await page.keyboard.press("Tab");
    await expect(cards(page).first()).toBeFocused();
  });

  test("点开卡片进入详情的地址", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    mock.groups = manyGroups();
    await page.goto("/albums?q=Album%2005");
    await expect(cards(page)).toHaveCount(10);
    const first = cards(page).first();
    const href = await first.getAttribute("href");
    await first.click();
    await expect(page).toHaveURL(new RegExp(`${href ?? "no-href"}$`));
  });

  test("封面：有封面的图片真的加载，没有封面时显示占位，加载失败说明原因", async ({ page, backend }) => {
    // 默认 12 个专辑：序号能被 3 整除的没有封面（4 个），其余 8 个有封面。
    const mock = await backend.start({ signedInAs: "curator" });
    mock.brokenArtworks.add("cover-001.png");
    await page.goto("/albums");
    await expect(cards(page)).toHaveCount(12);
    await expect(page.getByText("封面无法加载")).toHaveCount(1);
    await expect(cards(page).first()).toContainText("封面无法加载");
    const covers = cards(page).locator("img");
    await expect(covers).toHaveCount(7);
    await loadCovers(covers);
    // 没有封面：卡片仍有标题，不发图片请求。
    await expect(cards(page).nth(2)).toContainText("Album 003");
    await expect(cards(page).nth(2).locator("img")).toHaveCount(0);
    const requests = mock.callsTo("GET", /\/api\/v1\/artworks\//);
    expect(requests.map((call) => call.path).sort()).toEqual(
      ["001", "002", "004", "005", "007", "008", "010", "011"].map((label) => `/api/v1/artworks/cover-${label}.png`),
    );
    // 卡片取缩略图，不取原图。
    expect(new Set(requests.map((call) => call.search))).toEqual(new Set(["?size=512"]));
  });

  test("封面懒加载：图片都带 loading=lazy，逐一滚入视口后全部加载完成", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.groups = albumGroups(48, () => ({ artwork: true }));
    await page.goto("/albums");
    await expect(cards(page)).toHaveCount(48);
    const covers = cards(page).locator("img");
    await expect(covers).toHaveCount(48);
    await expect(covers.and(page.locator('img[loading="lazy"]'))).toHaveCount(48);
    await loadCovers(covers);
  });

  test("资料库没有专辑：管理员被引导去曲库，成员只被告知等待", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.groups = [];
    await page.goto("/albums");
    await expect(page.getByText("曲库中还没有专辑", { exact: true })).toBeVisible();
    await expect(page.getByText("添加音乐目录并扫描后，专辑会显示在这里。", { exact: true })).toBeVisible();
    await page.getByRole("link", { name: "添加音乐目录" }).click();
    await expect(heading(page, "曲库")).toBeVisible();

    const memberPage = await page.context().newPage();
    mock.session = "listener";
    await memberPage.goto("/albums");
    await expect(memberPage.getByText("曲库中还没有专辑", { exact: true })).toBeVisible();
    await expect(memberPage.getByText("管理员添加音乐并扫描后，专辑会显示在这里。", { exact: true })).toBeVisible();
    await expect(memberPage.getByRole("link", { name: "添加音乐目录" })).toHaveCount(0);
  });

  test("没有符合条件的专辑：说明并可以一键清除", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await page.goto("/albums?q=%E4%B8%8D%E5%AD%98%E5%9C%A8");
    await expect(page.getByText("没有符合条件的专辑", { exact: true })).toBeVisible();
    await expect(page.getByText("换个关键词，或清除筛选查看全部专辑。", { exact: true })).toBeVisible();
    await page.getByRole("link", { name: "清除筛选" }).click();
    await expect(page).toHaveURL(/\/albums$/);
    await expect(cards(page)).toHaveCount(12);
  });
});

/** 详情页的曲目行（曲目列表是页面里唯一的 ol）。 */
const trackRows = (page: Page) => page.locator("ol > li");
const evidenceSummary = (page: Page) => page.locator("summary", { hasText: "取值来历" });
const evidenceComparison = (page: Page) => page.getByRole("list", { name: "与外部信息不同的字段" });
const albumArtistSource = (page: Page) => page.getByRole("button", { name: "专辑艺人的出处" });
const albumArtistEvidence = (page: Page) => page.getByRole("dialog", { name: "专辑艺人的出处" });
const coverImage = (page: Page, title: string) => page.getByRole("img", { name: `《${title}》封面` });
const imageLoaded = (page: Page, title: string) => coverImage(page, title).evaluate((image) => (image as HTMLImageElement).naturalWidth > 0);

test.describe("专辑详情", () => {
  test("单版本专辑：头部、真实加载的封面、按介质分段的曲目与发行信息；没有版本导航", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const group = albumGroup(1, { title: "Sample Symphonies", album_artist: "Sample Orchestra", artist: "Sample Orchestra", year: 1998, medium_count: 2, track_count: 3, artwork: true });
    mock.groups = [group];
    await page.goto(`/albums/${group.id}`);

    await expect(heading(page, "Sample Symphonies")).toBeVisible();
    await expect(coverImage(page, "Sample Symphonies")).toBeVisible();
    await expect.poll(() => imageLoaded(page, "Sample Symphonies")).toBe(true);
    await expect(page.getByRole("region", { name: /^第 1 张/ }).getByRole("listitem")).toHaveCount(2);
    await expect(page.getByRole("region", { name: /^第 2 张/ }).getByRole("listitem")).toHaveCount(1);
    await expect(trackRows(page)).toHaveCount(3);
    await expect(page.getByRole("region", { name: "发行信息" }).getByText("Sample Label")).toBeVisible();
    await expect(page.getByRole("list", { name: "概况" }).getByText("6 分钟")).toBeVisible();
    await expect(page.getByRole("navigation", { name: "发行" })).toHaveCount(0);
    await expect(page.getByText(/个发行/)).toHaveCount(0);
    // 管理员接口只对管理员开放，成员的页面从不请求。
    expect(mock.callsTo("GET", /\/evidence$/)).toHaveLength(0);
  });

  test("多版本专辑：版本导航切换，地址、头部与曲目随之变化；后退、前进与刷新都还原", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const group = multiVersionGroup();
    mock.groups = [group];
    const versions = seedVersions(mock, group);
    await page.goto(`/albums/${group.id}`);

    const nav = page.getByRole("navigation", { name: "发行" });
    // 标签按年份区分：1977（代表版本）、1989、2001。
    await expect(nav.getByRole("link")).toHaveText(["1977", "1989", "2001"]);
    await expect(nav.getByRole("link", { name: /^1977 / })).toHaveAttribute("aria-current", "page");
    await expect(page.getByRole("list", { name: "概况" })).toContainText("曲目：12 首");

    await nav.getByRole("link", { name: /^1989 / }).click();
    await expect(page).toHaveURL(new RegExp(`/albums/${group.id}\\?release=${versions[1]?.id}$`));
    await expect(nav.getByRole("link", { name: /^1989 / })).toHaveAttribute("aria-current", "page");
    await expect(nav.getByRole("link", { name: /^1977 / })).not.toHaveAttribute("aria-current", "page");
    await expect(page.getByRole("list", { name: "概况" })).toContainText("曲目：13 首");
    await expect(trackRows(page)).toHaveCount(13);
    // 焦点留在被点击的链接上：只改查询参数的导航不把焦点抢回主内容区。
    await expect(nav.getByRole("link", { name: /^1989 / })).toBeFocused();

    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`/albums/${group.id}$`));
    await expect(nav.getByRole("link", { name: /^1977 / })).toHaveAttribute("aria-current", "page");
    await expect(trackRows(page)).toHaveCount(12);
    await page.goForward();
    await page.reload();
    await expect(nav.getByRole("link", { name: /^1989 / })).toHaveAttribute("aria-current", "page");
    await expect(trackRows(page)).toHaveCount(13);
    // 组详情读一次，切换版本只读各版本自己的详情。
    expect(mock.callsTo("GET", /\/release-groups\/[^/]+$/)).toHaveLength(2); // 首次加载与刷新各一次
  });

  test("不在本组成员里的 release：用替换历史的方式去掉，后退直接回到上一页", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const group = multiVersionGroup();
    mock.groups = [group];
    seedVersions(mock, group);
    await page.goto("/albums");
    await expect(cards(page)).toHaveCount(1);
    await page.goto(`/albums/${group.id}?release=00000000-0000-4000-8000-0000000000ff`);
    await expect(page).toHaveURL(new RegExp(`/albums/${group.id}$`));
    await expect(page.getByRole("navigation", { name: "发行" }).getByRole("link", { name: /^1977 / })).toHaveAttribute("aria-current", "page");
    // 如果规范化新增了历史项，后退会先回到带 release 的地址。
    await page.goBack();
    await expect(page).toHaveURL(/\/albums$/);
  });

  test("取值来历：成员只看到字段对照，从不请求完整证据接口", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const group = albumGroup(1, { title: "Sample Symphonies", medium_count: 1, track_count: 2 });
    mock.groups = [group];
    seedEvidenceComparison(mock, group.representative);
    await page.goto(`/albums/${group.id}`);
    await expect(evidenceSummary(page)).toBeVisible();
    await expect(evidenceComparison(page)).toHaveCount(0);

    await evidenceSummary(page).click();
    await expect(evidenceComparison(page)).toContainText("专辑艺人");
    await expect(evidenceComparison(page)).toContainText("External Orchestra");
    await expect(evidenceComparison(page).getByRole("button", { name: /出处|采用/ })).toHaveCount(0);
    expect(mock.callsTo("GET", /\/evidence$/)).toHaveLength(0);
  });

  test("取值来历：管理员点击字段出处后才请求完整证据", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    const group = albumGroup(1, { title: "Sample Symphonies", medium_count: 1, track_count: 2 });
    mock.groups = [group];
    seedEvidenceComparison(mock, group.representative);
    await page.goto(`/albums/${group.id}`);
    await expect(evidenceSummary(page)).toBeVisible();
    await expect(albumArtistSource(page)).toHaveCount(0);

    await evidenceSummary(page).click();
    await expect(albumArtistSource(page)).toBeVisible();
    expect(mock.callsTo("GET", /\/evidence$/)).toHaveLength(0);

    await albumArtistSource(page).click();
    const evidence = albumArtistEvidence(page);
    await expect(evidence.getByText("ALBUMARTIST", { exact: true })).toBeVisible();
    await expect(evidence.getByText("3 个文件", { exact: true })).toBeVisible();
    expect(mock.callsTo("GET", /\/evidence$/)).toHaveLength(1);
  });

  test("管理员的完整证据读取被拒绝（403）：就地提示，页面其余部分不受影响", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    const group = albumGroup(1, { title: "Sample Symphonies", medium_count: 1, track_count: 2 });
    mock.groups = [group];
    seedEvidenceComparison(mock, group.representative);
    mock.forbid.add(`GET /api/v1/releases/${group.representative.id}/evidence`);
    await page.goto(`/albums/${group.id}`);
    await evidenceSummary(page).click();
    await albumArtistSource(page).click();
    await expect(albumArtistEvidence(page).getByRole("alert")).toContainText("你没有权限查看出处。");
    await expect(evidenceComparison(page)).toContainText("专辑艺人");
    await expect(trackRows(page)).toHaveCount(2);
  });

  test("详情页封面加载失败：说明原因，重新加载发出第二次请求并显示图片", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const group = albumGroup(1, { title: "Sample Symphonies", artwork: true });
    mock.groups = [group];
    mock.brokenArtworks.add("cover-001.png");
    await page.goto(`/albums/${group.id}`);
    await expect(page.getByText("封面无法加载")).toBeVisible();
    const requests = () => mock.callsTo("GET", "/api/v1/artworks/cover-001.png").map((call) => call.search);
    expect(requests()).toEqual(["?size=512"]);

    mock.brokenArtworks.delete("cover-001.png");
    await page.getByRole("button", { name: "重新加载封面" }).click();
    await expect(coverImage(page, "Sample Symphonies")).toBeVisible();
    await expect.poll(() => imageLoaded(page, "Sample Symphonies")).toBe(true);
    await expect(page.getByText("封面无法加载")).toHaveCount(0);
    expect(requests()).toEqual(["?size=512", "?size=512"]);
  });

  test("没有封面的专辑：文字版面，不请求封面", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const group = albumGroup(1, { title: "Sample Symphonies", artwork: false });
    mock.groups = [group];
    await page.goto(`/albums/${group.id}`);
    await expect(page.getByRole("img", { name: "《Sample Symphonies》没有封面" })).toBeVisible();
    expect(mock.callsTo("GET", /\/api\/v1\/artworks\//)).toHaveLength(0);
  });

  test("所选版本在两次请求之间变得不可见：就地提示，回到代表版本", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const group = multiVersionGroup();
    mock.groups = [group];
    const versions = seedVersions(mock, group);
    mock.hiddenReleases.add(versions[1]?.id ?? "");
    await page.goto(`/albums/${group.id}?release=${versions[1]?.id}`);

    await expect(page.getByText("此发行已不存在")).toBeVisible();
    await expect(page.getByRole("navigation", { name: "发行" })).toBeVisible();
    await expect(trackRows(page)).toHaveCount(0);
    await page.getByRole("link", { name: "查看代表发行" }).click();
    await expect(page).toHaveURL(new RegExp(`/albums/${group.id}$`));
    await expect(trackRows(page)).toHaveCount(12);
    await expect(page.getByText("此发行已不存在")).toHaveCount(0);
  });

  test("专辑不存在：组 ID 不是 UUID 时不发请求，服务器没有这个组时同样提示", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    await page.goto("/albums/not-a-uuid");
    await expect(heading(page, "专辑不存在")).toBeVisible();
    expect(mock.callsTo("GET", /\/api\/v1\/release-groups\/not-a-uuid/)).toHaveLength(0);

    await page.goto("/albums/00000000-0000-4000-8000-0000000000aa");
    await expect(heading(page, "专辑不存在")).toBeVisible();
    await expect(page.getByText("该专辑可能已被移除，或地址不正确。", { exact: true })).toBeVisible();
    await page.getByRole("link", { name: "返回专辑列表" }).click();
    await expect(page).toHaveURL(/\/albums$/);
    await expect(heading(page, "专辑")).toBeVisible();
  });

  test("从列表进入详情再返回：搜索词、筛选与页码恢复，列表从头开始显示", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    // 每个组都需要关注：搜索 Album 并筛选后仍有两页。
    mock.groups = albumGroups(120, () => ({ attention_count: 1 }));
    await page.goto("/albums?q=Album&attention=required&page=2");
    await expect(cards(page)).toHaveCount(48);
    await cards(page).first().click();
    await expect(page).toHaveURL(/\/albums\/[0-9a-f-]{36}$/);
    await page.getByRole("link", { name: "返回专辑列表" }).click();
    await expect(page).toHaveURL(/\/albums\?q=Album&attention=required&page=2$/);
    await expect(pager(page).locator('[aria-current="page"]')).toContainText("第 2 / 3 页");
    await expect(cards(page).first()).toContainText("Album 049");
  });

  test("手机专辑页：封面放大到 250px 居中，标题居中；宽屏封面在左", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const group = albumGroup(1, { title: "Sample Symphonies", medium_count: 1, track_count: 2, artwork: true });
    mock.groups = [group];
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/albums/${group.id}`);
    await expect(heading(page, "Sample Symphonies")).toBeVisible();
    const main = await page.locator("#main").boundingBox();
    const cover = await page.locator("header [data-variant='detail']").boundingBox();
    if (main === null || cover === null) throw new Error("主内容区或封面不可见");
    expect(Math.round(cover.width)).toBe(250);
    expect(Math.abs(cover.x + cover.width / 2 - (main.x + main.width / 2))).toBeLessThanOrEqual(2);
    await expect(heading(page, "Sample Symphonies")).toHaveCSS("text-align", "center");

    await page.setViewportSize({ width: 1440, height: 900 });
    const wideMain = await page.locator("#main").boundingBox();
    const wideCover = await page.locator("header [data-variant='detail']").boundingBox();
    const title = await heading(page, "Sample Symphonies").boundingBox();
    if (wideMain === null || wideCover === null || title === null) throw new Error("宽屏的主内容区、封面或标题不可见");
    expect(wideCover.x + wideCover.width).toBeLessThan(title.x);
    expect(wideCover.x - wideMain.x).toBeLessThan(wideMain.width / 4);
  });

  test("长标题：完整显示，页面不出现横向滚动", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const group = albumGroup(1, { title: LONG_TITLE, medium_count: 1, track_count: 2 });
    mock.groups = [group];
    expect([...LONG_TITLE].length).toBeGreaterThan(1000);
    await page.goto(`/albums/${group.id}`);
    await expect(heading(page, LONG_TITLE)).toBeVisible();
  });
});

for (const width of [1440, 390]) {
  test(`${width}px：曲目选中显示详情，宽屏右键菜单与手机底部面板可用`, async ({ page, backend }) => {
    await page.setViewportSize({ width, height: 900 });
    const mock = await backend.start({ signedInAs: "listener" });
    const group = albumGroup(1, { medium_count: 1, track_count: 2 });
    mock.groups = [group];
    await page.goto(`/albums/${group.id}`);
    const row = page.locator("[data-track-row]").first();
    await expect(row).toBeVisible();
    if (width === 1440) {
      await row.getByText("Track 01", { exact: true }).click({ button: "right" });
      const menu = page.getByRole("menu", { name: "《Track 01》的操作" });
      await expect(menu).toBeVisible();
      await expect(menu.getByRole("menuitem").first()).toHaveText("播放");
      await menu.getByRole("menuitem", { name: "曲目信息", exact: true }).click();
      await expect(page.getByRole("complementary", { name: "发行信息" }).getByRole("region", { name: "曲目信息" })).toBeVisible();
      await expect(page.getByRole("heading", { name: "曲目信息", exact: true })).toBeFocused();
      await expect(page.getByRole("dialog", { name: "曲目信息" })).toHaveCount(0);
    } else {
      await row.getByText("Track 01", { exact: true }).click();
      const sheet = page.getByRole("dialog", { name: "曲目信息", exact: true });
      await expect(sheet).toBeVisible();
      await expect(sheet.getByRole("region", { name: "曲目信息" })).toBeVisible();
      const bounds = await sheet.boundingBox();
      if (bounds === null) throw new Error("底部面板不可见");
      expect(bounds.y).toBeGreaterThan(0);
      expect(Math.abs(bounds.y + bounds.height - 900)).toBeLessThanOrEqual(2);
      expect(await sheet.evaluate((node) => node.scrollWidth - node.clientWidth)).toBeLessThanOrEqual(0);
    }
    await expect(row).toHaveAttribute("data-selected", "");
    await expectNoHorizontalOverflow(page, "曲目信息");
    const violations = await axeViolations(page);
    expect(violations.map(({ id, nodes }) => ({ id, targets: nodes.map((node) => node.target) }))).toEqual([]);
    await page.getByRole("button", { name: "关闭曲目信息" }).click();
    await expect(page.getByRole("region", { name: "曲目信息" })).toHaveCount(0);
    await expect(row).not.toHaveAttribute("data-selected", "");
  });
}
