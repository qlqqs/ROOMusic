import { albumGroup } from "../src/test/catalog-data";
import { claimDetail, suggestionOf } from "../src/test/claim-data";
import { seedClaim, seedIssues } from "../src/test/governance-data";
import { inboxPlugin, inboxPluginCandidate, seedInboxSources, seedMatches, seedRemovedInboxSources } from "../src/test/matches-data";
import { expectMinimumFontSize, expectNoDocumentScroll, expectNoHorizontalOverflow, expectNoSeriousViolations, expectVisibleFocusRing } from "./support/checks";
import { seedArtistsE2E } from "./support/artist-seed";
import { artistKeyActivate, artistTabTo } from "./support/artists";
import { expect, test } from "./support/fixtures";
import { expectStewardHandoff } from "./support/steward-handoff";
import { installStewardMock } from "./support/steward";

const releasePath = (id: string) => `/inbox?item=release%3A${id}`;
const uuid = /^[\da-f-]{36}$/;

test("待处理横跨来源，一张专辑只占一行，选插件候选后可以撤销对应", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  const { first } = seedMatches(mock.curation, mock);
  seedInboxSources(mock.curation, first.release_id);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/inbox?category=source");
  const list = page.getByRole("region", { name: "待处理的事项" });
  const row = list.getByRole("link", { name: /^潮线以北/ });
  await expect(row).toHaveCount(1);
  await row.click();
  const sources = page.getByRole("region", { name: /^外部来源/ });
  await expect(sources.getByRole("listitem")).toHaveCount(3);
  await expect(sources.getByRole("listitem").last()).toHaveAttribute("data-off", "");
  await expect(sources.getByText("停用唱片档案")).toBeVisible();
  await sources.getByRole("button", { name: "找候选" }).click();
  await sources.getByRole("button", { name: `就是这张：${inboxPluginCandidate.title}` }).click();
  await expect.poll(() => mock.callsTo("POST", `/api/v1/admin/curation/releases/${first.release_id}/external-match`).length).toBe(1);
  const [write] = mock.callsTo("POST", `/api/v1/admin/curation/releases/${first.release_id}/external-match`);
  expect(write?.body).toEqual({ entity: "release", source: inboxPlugin.id, external_id: inboxPluginCandidate.external_id });
  expect(write?.idempotencyKey).toMatch(uuid);
  await expect(page.getByText(/已对应到 合成唱片档案/)).toBeVisible();
  await expect(row).toHaveAccessibleName(/已处理$/);
  await sources.getByRole("button", { name: `撤销对应：${inboxPlugin.name}` }).click();
  await expect(row).toHaveAccessibleName(/外部来源都没认出/);
});

test("已删除插件的自动对应按识别结果中的操作编号撤销", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  const { first } = seedMatches(mock.curation, mock);
  const { matched, operationId } = seedRemovedInboxSources(mock.curation, first.release_id);
  seedIssues(mock.governance, first.release_id, {
    unidentified: { mode: "no_match", method: "search", basis: "a".repeat(64), status: "open", review: null },
  });
  await page.goto(releasePath(first.release_id));
  const sources = page.getByRole("region", { name: /^外部来源/ });
  const row = sources.getByRole("listitem").filter({ hasText: matched.name });
  await expect(row).toHaveAttribute("data-off", "");
  await expect(row.getByText("插件已删除")).toBeVisible();
  await row.getByRole("button", { name: `撤销对应：${matched.name}` }).click();
  await expect(page.getByText("已撤销对应。")).toBeVisible();
  expect(mock.callsTo("POST", `/api/v1/operations/${operationId}/revert`)).toHaveLength(1);
  await expect(row).toHaveCount(0);
});

test("归组核对后行留在原处，可撤销或从已处理取消核对", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  const group = albumGroup(1, { title: "合成归组专辑" });
  const id = group.representative.id;
  mock.groups = [group];
  seedIssues(mock.governance, id, { grouping: { sourceRefs: ["synthetic/01.flac"] } });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/");
  await page.getByRole("navigation", { name: "主导航" }).getByRole("link", { name: "待处理", exact: true }).click();
  await page.getByRole("link", { name: /^合成归组专辑/ }).click();
  await expect(page).toHaveURL(/item=release%3A/);
  const review = page.getByRole("button", { name: "确实是几个发行：归组冲突" });
  await artistTabTo(page, review);
  await expectVisibleFocusRing(page, "核对归组问题");
  await page.keyboard.press("Enter");
  await expect(page.getByText("已将“归组冲突”标记为已核对", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: /^合成归组专辑.*已处理$/ })).toBeVisible();
  const [call] = mock.callsTo("POST", `/api/v1/releases/${id}/issue-review`);
  expect(call?.body).toEqual({ expected_revision: 1, issue: "grouping", action: "review", basis: expect.stringMatching(/^[\da-f]{64}$/) });
  await page.getByRole("button", { name: "撤销", exact: true }).click();
  await expect(page.getByText("已撤销此次核对，问题已恢复为之前的状态")).toBeVisible();
  await review.click();
  await expect(page.getByText("已将“归组冲突”标记为已核对", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "已处理", exact: true }).click();
  await page.getByRole("link", { name: /^合成归组专辑.*已核对（你）/ }).click();
  await page.getByRole("button", { name: "取消核对：归组冲突" }).click();
  await expect(page.getByText("已取消“归组冲突”的核对")).toBeVisible();
});

test("在已处理复核整张专辑的忽略，并撤销所有来源的忽略", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  const { first } = seedMatches(mock.curation, mock);
  seedInboxSources(mock.curation, first.release_id);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(releasePath(first.release_id));
  const sources = page.getByRole("region", { name: /^外部来源/ });
  await sources.getByRole("button", { name: "确认都不匹配…" }).click();
  const form = sources.getByRole("region", { name: "确认都不匹配", exact: true });
  await form.getByRole("button", { name: "确认都不匹配", exact: true }).click();
  await expect(form.getByText("请填写不匹配的原因。")).toBeVisible();
  await form.getByRole("textbox", { name: "不匹配的原因" }).fill("本地是自制合集");
  await form.getByRole("button", { name: "确认都不匹配", exact: true }).click();
  await expect(page.getByText(/已确认外部来源里没有这张专辑/)).toBeVisible();
  const [dismissed] = mock.callsTo("POST", /\/match-dismissal$/);
  expect(dismissed?.body).toEqual({ scope: "release", reason: "本地是自制合集" });
  await page.getByRole("link", { name: "已处理", exact: true }).click();
  await page.getByRole("link", { name: "已忽略，1 项" }).click();
  await page.getByRole("link", { name: /^潮线以北.*已忽略（你）/ }).click();
  await expect(sources.getByText("已确认不匹配", { exact: true })).toHaveCount(2);
  await sources.getByRole("button", { name: "撤销确认不匹配：MusicBrainz" }).click();
  await expect(page.getByText("已撤销对应。")).toBeVisible();
  await page.getByRole("link", { name: /^待处理，/ }).click();
  await expect(page.getByRole("link", { name: /^潮线以北.*外部来源都没认出/ })).toBeVisible();
});

test("模型修正的出处可用键盘打开并按 Esc 返回", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  const { corrected } = seedMatches(mock.curation, mock);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`/inbox?view=done&category=corrected&item=release%3A${corrected.representative.id}`);
  const source = page.getByRole("button", { name: "专辑艺人的出处" });
  await artistKeyActivate(page, source);
  await expect(page.getByText("合成歌手/潮间带/01.flac", { exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(source).toBeFocused();
  await expect(page.getByText("合成歌手/潮间带/01.flac", { exact: true })).toHaveCount(0);
});

test("配对后的认领预览记录目标，提交并撤销认领", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  const target = albumGroup(1, { title: "合成新发行" });
  const old = claimDetail(1, { title: "合成旧发行", suggestions: [suggestionOf(target, ["same_files", "same_directory"], 2)] });
  mock.groups = [target];
  seedClaim(mock.governance, old);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/inbox?category=claim");
  await artistKeyActivate(page, page.getByRole("link", { name: /^合成旧发行/ }));
  await artistKeyActivate(page, page.getByRole("radio", { name: /合成新发行/ }), "Space");
  await expect(page).toHaveURL(new RegExp(`target=${target.representative.id}`));
  await expect(page.getByRole("region", { name: "认领到《合成新发行》的预览" })).toBeVisible();
  await artistKeyActivate(page, page.getByRole("button", { name: "认领到《合成新发行》" }));
  await expect.poll(() => mock.governance.claims.has(old.release.id)).toBe(false);
  const [claim] = mock.callsTo("POST", `/api/v1/releases/${target.representative.id}/claim`);
  expect(claim?.body).toMatchObject({ source_release_id: old.release.id, source_revision: old.revision, preview: expect.stringMatching(/^[\da-f]{64}$/) });
  expect(claim?.idempotencyKey).toMatch(uuid);
  await expect(page.getByText(/已将《合成旧发行》上的修改认领到《合成新发行》/)).toBeVisible();
  await expect(page.getByRole("link", { name: /^合成旧发行.*已处理$/ })).toBeVisible();
  await artistKeyActivate(page, page.getByRole("button", { name: "撤销", exact: true }));
  await expect(page.getByRole("link", { name: /^合成旧发行.*待认领/ })).toBeVisible();
});

test("名称相近的候选可用键盘忽略、在已处理恢复并刷新", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  seedArtistsE2E(mock);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/inbox?category=artist");
  const queue = page.getByRole("region", { name: "待处理的事项" });
  await artistKeyActivate(page, queue.getByRole("link", { name: /可能是同一位艺人/ }).first());
  await artistKeyActivate(page, page.getByRole("button", { name: /^忽略“/ }));
  await expect(page.getByText("已忽略，这两个名称不再提示", { exact: true })).toBeVisible();
  await artistKeyActivate(page, page.getByRole("link", { name: "已处理", exact: true }));
  const tabs = page.getByRole("navigation", { name: "待处理与已处理" });
  await expect(tabs.locator('a[aria-current="page"]')).toHaveCount(1);
  const ignored = page.getByRole("region", { name: "已处理的事项" }).getByRole("link", { name: /已忽略（你）/ });
  await artistKeyActivate(page, ignored);
  await page.reload();
  const restore = page.getByRole("button", { name: /^恢复提示：/ });
  await artistKeyActivate(page, restore);
  await expect(page.getByText(/已恢复提示/)).toBeVisible();
  const writes = mock.callsTo("POST", /\/candidate-ignore$/);
  expect(writes).toHaveLength(2);
  expect(writes[0]?.body).toMatchObject({ ignored: true });
  expect(writes[1]?.body).toMatchObject({ ignored: false });
  expect(writes[1]?.idempotencyKey).not.toBe(writes[0]?.idempotencyKey);
});

test("管理员从待处理交给管家，提示带当前页名称且不自动发送", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  seedMatches(mock.curation, mock);
  const steward = await installStewardMock(page, { displayName: "管家" });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/inbox");
  const prompt = "处理待处理页的事项";
  const input = await expectStewardHandoff(page, page.getByRole("button", { name: "交给管家" }), steward, prompt);
  await expect(input).toBeFocused();
  await expect(input).toHaveJSProperty("selectionStart", prompt.length);
});

for (const width of [375, 768, 1024, 1280, 1440]) {
  test(`长标题、来源与待处理详情在 ${width}px 可用`, async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    const title = "群山回声 Echoes 無伴奏".repeat(55);
    const group = albumGroup(1, { title, artist: "合成四重奏" });
    const id = group.representative.id;
    mock.groups = [group];
    seedInboxSources(mock.curation, id);
    seedIssues(mock.governance, id, { grouping: { sourceRefs: ["synthetic/01.flac"] } });
    await page.emulateMedia({ colorScheme: width % 3 === 0 ? "dark" : "light" });
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/inbox?category=source");
    const list = page.getByRole("region", { name: "待处理的事项" });
    await expect(list.getByRole("link", { name: /群山回声/ })).toBeVisible();
    await expectNoHorizontalOverflow(page, "待处理列表");
    await list.getByRole("link", { name: /群山回声/ }).click();
    await expect(page.getByRole("heading", { name: title, level: 2 })).toBeVisible();
    const back = page.getByRole("link", { name: "返回列表" });
    if (width === 1440) {
      await expect(back).toHaveCount(0);
      await expect(list).toBeVisible();
    } else if (width === 375) {
      await expect(list).toHaveCount(0);
      await expect(back).toBeVisible();
    }
    await expectNoHorizontalOverflow(page, "待处理详情");
    if (width >= 768) await expectNoDocumentScroll(page, "待处理详情");
    await expectMinimumFontSize(page, "待处理详情");
    await expectNoSeriousViolations(page, "待处理详情");
    if (width === 375) {
      await back.click();
      await expect(page).toHaveURL(/inbox\?category=source$/);
    }
  });
}

test("普通成员没有待处理入口，直接打开详情也不请求管理数据", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "listener" });
  const { first } = seedMatches(mock.curation, mock);
  await page.goto(releasePath(first.release_id));
  await expect(page.getByRole("heading", { name: "需要管理员权限" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "主导航" }).getByRole("link", { name: "待处理" })).toHaveCount(0);
  expect(mock.callsTo("GET", "/api/v1/admin/inbox")).toHaveLength(0);
  expect(mock.callsTo("GET", `/api/v1/releases/${first.release_id}/issues`)).toHaveLength(0);
});
