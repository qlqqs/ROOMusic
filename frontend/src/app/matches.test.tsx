import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { decodeConflictPage } from "../features/curation/api/decoders";
import { setDockOpen } from "../features/steward/dock-store";
import { sampleBody } from "../test/api-samples";
import { failure } from "../test/catalog-data";
import { respondToDismissalRevert, respondToMatchSelection, respondToRelaxedRevert } from "../test/curation-data";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { installCurationApi } from "../test/fake-curation";
import { installStewardApi, settingsOf } from "../test/fake-steward";
import { jsonResponse } from "../test/http";
import { candidateGood, candidateMismatch, conflictAlbumTitle, conflictDirectory, seedMatches } from "../test/matches-data";
import { renderApp } from "../test/render-app";

const queue = () => screen.findByRole("region", { name: "有冲突的专辑" });
const tabs = async () => within(await screen.findByRole("navigation", { name: "外部匹配" }));
const route = (release: string) => `/matches?release=${release}`;
const endpoint = (release: string, action: string) => `/api/v1/admin/curation/releases/${release}/${action}`;

function setup() {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  installOverviewApi(api);
  const catalog = installCatalogApi(api);
  const curation = installCurationApi(api);
  return { api, curation, ...seedMatches(curation, catalog) };
}

afterEach(() => setDockOpen(false));

it("只在有冲突标签的列表里交给管家，草稿带上冲突类别", async () => {
  const { api } = setup();
  installStewardApi(api, { settings: settingsOf({ display_name: "管家" }) });
  const user = userEvent.setup();
  renderApp({ path: "/matches?category=structure" });
  const list = within(await queue());
  await list.findByRole("link", { name: "曲目结构对不上，1 张", current: "page" });
  const button = await list.findByRole("button", { name: "交给管家" });
  await user.click(button);
  const panel = await screen.findByRole("complementary", { name: "管家" });
  expect(within(panel).getByRole("textbox", { name: "问问管家" })).toHaveProperty("value", "处理外部匹配页有冲突的专辑（类别：曲目结构对不上）");

  for (const name of [/^放宽匹配/, /^模型修正/]) {
    const navigation = await tabs();
    await user.click(navigation.getByRole("link", { name }));
    expect(await navigation.findByRole("link", { name, current: "page" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "交给管家" })).toBeNull();
  }
});

it("标签计数在读取冲突列表后采用缓存，侧栏与我的页共用这个数字", async () => {
  setup();
  const user = userEvent.setup();
  const { runtime } = renderApp({ path: "/matches?tab=relaxed" });
  const nav = within(await screen.findByRole("navigation", { name: "主导航" }));
  expect(nav.getByRole("link", { name: "外部匹配" }).getAttribute("aria-describedby")).toBeNull();
  const matchesTabs = await tabs();
  expect(await matchesTabs.findByRole("link", { name: "放宽匹配，2 张", current: "page" })).toBeTruthy();
  expect(matchesTabs.getAllByRole("link", { current: "page" })).toHaveLength(1);
  expect(await (await tabs()).findByRole("link", { name: "模型修正，1 张" })).toBeTruthy();
  await user.click(await (await tabs()).findByRole("link", { name: "有冲突，7 张" }));
  expect(await (await tabs()).findByRole("link", { name: "有冲突，2 张", current: "page" })).toBeTruthy();
  expect(nav.getByRole("link", { name: "外部匹配", description: "2 张有冲突的专辑" })).toBeTruthy();
  await act(async () => { await runtime.router.navigate({ to: "/me" }); });
  const main = within(await screen.findByRole("main"));
  expect(await main.findByRole("link", { name: "外部匹配", description: "2 张有冲突的专辑" })).toBeTruthy();
});

it("空列表说明没有冲突，URL 当前类别即使数目为零也保留", async () => {
  const { curation } = setup();
  curation.conflicts = [];
  const user = userEvent.setup();
  const { history } = renderApp({ path: "/matches?category=text" });
  const list = within(await queue());
  const categories = within(list.getByRole("navigation", { name: "冲突类别" }));
  expect(await list.findByText("这一类没有有冲突的专辑。")).toBeTruthy();
  expect(categories.getAllByRole("link").map((link) => link.getAttribute("aria-label"))).toEqual(["全部，0 张", "标题或艺人对不上，0 张"]);
  expect(categories.getByRole("link", { name: "标题或艺人对不上，0 张", current: "page" })).toBeTruthy();
  await user.click(categories.getByRole("link", { name: "全部，0 张" }));
  expect(await list.findByText("没有分不出版本的专辑。")).toBeTruthy();
  expect(history.location.href).toBe("/matches");
});

it("过滤和 J/K 写入地址，详情显示本地资料并按标题与艺人归组，焦点与鼠标标记不同曲数", async () => {
  const { first, next } = setup();
  const user = userEvent.setup();
  const { history } = renderApp({ path: "/matches" });
  const list = within(await queue());
  const categories = within(list.getByRole("navigation", { name: "冲突类别" }));
  const structure = await categories.findByRole("link", { name: "曲目结构对不上，1 张" });
  expect(structure.querySelector("svg")).toBeTruthy();
  expect(categories.queryByRole("link", { name: /^条码、ISRC/ })).toBeNull();
  await user.click(structure);
  expect(history.location.href).toBe("/matches?category=structure");
  await waitFor(() => expect(list.queryByRole("link", { name: /^离岸列车/ })).toBeNull());
  await user.click(categories.getByRole("link", { name: "全部，2 张" }));

  await user.click(await list.findByRole("link", { name: /^潮线以北，纸屿/ }));
  const detail = within(await screen.findByRole("article", { name: conflictAlbumTitle }));
  expect(history.location.href).toBe(route(first.release_id));
  for (const fact of [conflictDirectory, "1998", "CD", "单碟首版"]) expect(await detail.findByText(fact)).toBeTruthy();
  expect(detail.getByRole("link", { name: "打开这张专辑" }).getAttribute("href")).toBe(`/albums/${first.group_id}?release=${first.release_id}`);
  expect(detail.getByRole("button", { name: "收起《潮线以北》的 2 个版本", expanded: true })).toBeTruthy();
  const otherGroup = detail.getByRole("button", { name: "展开《潮线以南》的 2 个版本", expanded: false });
  const rows = detail.getAllByRole("row");
  expect(rows[1]?.textContent).toContain("潮线以北");
  expect(rows[1]?.textContent).not.toContain("盐风");
  expect(detail.getByRole("button", { name: /潮线以北 盐风/ })).toBeTruthy();
  expect(detail.getByText("潮线以南").hasAttribute("data-mismatch")).toBe(true);

  const pick = detail.getByRole("button", { name: candidateMismatch });
  const mismatchRow = pick.closest("tr");
  expect(mismatchRow?.querySelector("[data-mismatch]")?.textContent).toBe("12");
  await user.hover(pick);
  const card = screen.getByRole("article", { name: conflictAlbumTitle });
  expect(card.querySelector("[data-hot]")?.textContent).toBe("10 首");
  await user.unhover(pick);
  expect(card.querySelector("[data-hot]")).toBeNull();
  pick.focus();
  await waitFor(() => expect(card.querySelector("[data-hot]")).toBeTruthy());
  await user.click(otherGroup);
  expect(detail.getByRole("button", { name: "收起《潮线以南》的 2 个版本", expanded: true })).toBeTruthy();
  expect(detail.getByText("RM-2001")).toBeTruthy();

  await user.keyboard("j");
  expect(await screen.findByRole("article", { name: "离岸列车" })).toBeTruthy();
  expect(history.location.href).toBe(route(next.release_id));
  await user.keyboard("k");
  expect(await screen.findByRole("article", { name: conflictAlbumTitle })).toBeTruthy();
});

it("选择成功时等待服务器核对，原位置标为已处理，保留详情并可展开其余候选", async () => {
  const { api, curation, first, next, matching } = setup();
  const path = endpoint(first.release_id, "match-selection");
  const pending = deferred<void>();
  api.on("POST", path, async ({ body }) => {
    await pending.promise;
    const response = respondToMatchSelection(curation, first.release_id, body);
    return jsonResponse(response.status, response.body);
  });
  const user = userEvent.setup();
  const { history } = renderApp({ path: route(first.release_id) });
  await user.click(await screen.findByRole("button", { name: candidateGood }));
  try {
    expect(await screen.findByText("正在核对…")).toBeTruthy();
    expect(screen.getByRole("button", { name: candidateMismatch })).toHaveProperty("disabled", true);
  } finally {
    pending.resolve();
  }
  expect(await screen.findByText(/已选这一版，封面/)).toBeTruthy();
  const list = within(await queue());
  const selected = await list.findByRole("link", { name: /^潮线以北，纸屿，已处理$/, current: "page" });
  expect(list.getAllByRole("listitem")[0]?.contains(selected)).toBe(true);
  expect(await (await tabs()).findByRole("link", { name: "有冲突，1 张" })).toBeTruthy();
  expect(await screen.findByRole("link", { name: "外部匹配", description: "1 张有冲突的专辑" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "在操作记录里查看" }).getAttribute("href")).toBe(`/settings/operations?release=${first.release_id}`);
  expect(screen.queryByRole("button", { name: candidateMismatch })).toBeNull();
  await user.click(screen.getByRole("button", { name: "其余 4 个候选已收起" }));
  expect(screen.getByRole("button", { name: candidateMismatch })).toHaveProperty("disabled", true);
  expect(api.requestsTo("POST", path).map(({ body }) => body)).toEqual([{ source: first.source, snapshot_id: first.snapshot_id, external_id: matching.external_id }]);

  await user.click(screen.getByRole("button", { name: "下一项" }));
  expect(history.location.href).toBe(route(next.release_id));
});

it.each([
  ["insufficient_corroboration", "这一版有 12 首，本地是 10 首，曲目结构对不上，没有写入。"],
  ["item_stale", "候选已经变了，页面刷新后请再看一下。"],
])("选择返回 %s 后保留候选，可用同一个幂等键重试", async (code, message) => {
  const { api, curation, first, mismatch } = setup();
  const path = endpoint(first.release_id, "match-selection");
  api.on("POST", path, () => {
    const result = failure(409, code, "核对未通过");
    return jsonResponse(result.status, result.body);
  });

  const user = userEvent.setup();
  renderApp({ path: route(first.release_id) });
  const pick = await screen.findByRole("button", { name: candidateMismatch });
  await user.click(pick);
  const error = await screen.findByText(message);
  if (code === "insufficient_corroboration") {
    expect(error.getAttribute("role")).toBe("alert");
    expect(error.closest("tr")?.previousElementSibling?.contains(pick)).toBe(true);
  } else {
    expect(error.closest('[role="alert"]')).toBeTruthy();
  }
  expect(curation.conflicts).toHaveLength(2);
  expect(pick).toHaveProperty("disabled", false);
  expect(screen.queryByText(/已选这一版，封面/)).toBeNull();

  api.on("POST", path, ({ body }) => {
    const result = respondToMatchSelection(curation, first.release_id, body);
    return jsonResponse(result.status, result.body);
  });
  await user.click(pick);
  expect(await screen.findByText(/已选这一版，封面/)).toBeTruthy();
  const requests = api.requestsTo("POST", path);
  expect(requests.map(({ body }) => body)).toEqual(Array.from({ length: 2 }, () => ({ source: first.source, snapshot_id: first.snapshot_id, external_id: mismatch.external_id })));
  const key = requests[0]?.headers.get("Idempotency-Key");
  expect(key).toMatch(/^[0-9a-f-]{36}$/);
  expect(requests[1]?.headers.get("Idempotency-Key")).toBe(key);
});

it("当前页没有所选发行时从 match-results 读取候选，重新查询显示进行中与排队提示", async () => {
  const { api, first } = setup();
  const pending = deferred<Response>();
  const path = endpoint(first.release_id, "recheck");
  api.on("POST", path, () => pending.promise);
  const user = userEvent.setup();
  renderApp({ path: `${route(first.release_id)}&category=duration` });
  expect(await screen.findByRole("button", { name: candidateGood })).toBeTruthy();
  expect(api.requestsTo("GET", endpoint(first.release_id, "match-results"))).toHaveLength(1);
  expect(within(await queue()).queryByRole("link", { name: /^潮线以北/ })).toBeNull();
  const button = screen.getByRole("button", { name: "重新查询" });
  await user.click(button);
  try {
    expect(button.parentElement?.hasAttribute("data-spinning")).toBe(true);
  } finally {
    pending.resolve(new Response(null, { status: 202, headers: { "Content-Length": "0" } }));
  }
  expect(await screen.findByText("已排上重新查询，结果由后台写回。")).toBeTruthy();
  expect(screen.getByRole("button", { name: "已排上重新查询" })).toHaveProperty("disabled", true);
});

it("列出真实单曲样本的录音候选并提交指定录音", async () => {
  const { api, curation } = setup();
  curation.conflicts = decodeConflictPage(sampleBody("curation/conflicts-recording")).items;
  const item = curation.conflicts[0];
  const [first, second] = item?.candidates ?? [];
  if (item === undefined || first === undefined || second === undefined) throw new Error("缺少单曲录音冲突样本");
  expect([first.entity, second.entity]).toEqual(["recording", "recording"]);

  renderApp({ path: route(item.release_id) });
  expect(await screen.findByRole("button", { name: new RegExp(`^选这一版：${first.title} `) })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: new RegExp(`^选这一版：${second.title} `) }));
  expect(await screen.findByText(/已选这一版，封面/)).toBeTruthy();
  expect(api.requestsTo("POST", endpoint(item.release_id, "match-selection")).map(({ body }) => body)).toEqual([
    { source: item.source, snapshot_id: item.snapshot_id, external_id: second.external_id },
  ]);
});

it("整批撤销放宽匹配中断时保留分段进度，续撤沿用游标与幂等键", async () => {
  const { api, curation } = setup();
  curation.revertPageSize = 1;
  const path = "/api/v1/admin/curation/relaxed-matches/revert";
  const pending = deferred<void>();
  let attempts = 0;
  api.on("POST", path, async ({ body, headers }) => {
    attempts++;
    if (attempts === 2) {
      await pending.promise;
      const response = failure(503, "database_unavailable", "数据库不可用");
      return jsonResponse(response.status, response.body);
    }
    const response = respondToRelaxedRevert(curation, headers.get("Idempotency-Key"), body);
    return jsonResponse(response.status, response.body);
  });
  const user = userEvent.setup();
  renderApp({ path: "/matches?tab=relaxed" });
  await screen.findByRole("link", { name: "全部，2 张" });
  await user.click(screen.getByRole("button", { name: "放宽匹配的更多操作" }));
  await user.click(screen.getByRole("menuitem", { name: "撤销全部放宽匹配（2 张）" }));
  const dialog = within(await screen.findByRole("dialog", { name: "撤销全部放宽规则匹配？" }));
  await user.click(dialog.getByRole("button", { name: "撤销" }));
  try {
    expect(await dialog.findByText("已撤销 1 张…")).toBeTruthy();
  } finally {
    pending.resolve();
  }
  expect(await dialog.findByText("已撤销 1 张，还没有做完")).toBeTruthy();
  await user.click(dialog.getByRole("button", { name: "继续撤销" }));
  expect(await screen.findByText("至少撤销了 2 张。")).toBeTruthy();
  const requests = api.requestsTo("POST", path);
  expect(requests).toHaveLength(3);
  expect(requests[0]?.body).toEqual({ scope: "all" });
  expect(requests[1]?.body).toEqual({ scope: "all", cursor: expect.any(String) });
  expect(requests[2]?.body).toEqual(requests[1]?.body);
  expect(new Set(requests.map(({ headers }) => headers.get("Idempotency-Key"))).size).toBe(1);
});

it("修正按生效状态分段，出处浮层高亮原文并可用 Esc 或点外部关闭", async () => {
  setup();
  const user = userEvent.setup();
  const { history } = renderApp({ path: "/matches?tab=corrections" });
  const states = within(await screen.findByRole("navigation", { name: "模型修正的状态" }));
  expect(await states.findByRole("link", { name: "生效中，1 张", current: "page" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "潮间带" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: /^《潮间带》的 \d+ 项修正$/ }));
  const trigger = screen.getByRole("button", { name: "专辑艺人的出处" });
  trigger.focus();
  await user.keyboard("{Enter}");
  const popover = await screen.findByRole("dialog", { name: "专辑艺人的出处" });
  expect(within(popover).getByText("合成歌手/潮间带/01.flac")).toBeTruthy();
  expect(popover.querySelector("mark")?.textContent).toBe("合成歌手");
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(document.activeElement).toBe(trigger);
  await user.click(trigger);
  expect(screen.getByRole("dialog")).toBeTruthy();
  await user.click(screen.getByRole("heading", { name: "外部匹配", level: 1 }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
  await user.click(states.getByRole("link", { name: "已不再生效，1 张" }));
  expect(history.location.search).toBe("?tab=corrections&state=inactive");
  expect(await screen.findByRole("link", { name: "退潮以后" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "潮间带" })).toBeNull();
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("模型修正暂停且有搁置目录时，更多操作仍只提供撤销全部", async () => {
  const { curation } = setup();
  curation.corrections.progress = { ...curation.corrections.progress, shelved: 2, waiting: 3, pause_reason: "correction_rejections" };
  const user = userEvent.setup();
  renderApp({ path: "/matches?tab=corrections" });
  const menuButton = await screen.findByRole("button", { name: "模型修正的更多操作" });
  await (await tabs()).findByRole("link", { name: "模型修正，1 张" });
  await user.click(menuButton);
  const menu = within(await screen.findByRole("menu"));
  expect(menu.getByRole("menuitem", { name: "撤销全部模型修正" })).toHaveProperty("disabled", false);
  expect(menu.queryByRole("menuitem", { name: /重试搁置的目录/ })).toBeNull();
});

it("哪一版都对不上时确认不对应：理由必填，移到已忽略，在详情里能撤销", async () => {
  const { api, curation, first } = setup();
  const user = userEvent.setup();
  renderApp({ path: route(first.release_id) });
  await user.click(await screen.findByRole("button", { name: "确认不对应…" }));
  const form = await screen.findByRole("region", { name: "确认不对应" });
  // 候选在填写理由时不能再选。
  expect(screen.getByRole("button", { name: candidateGood })).toHaveProperty("disabled", true);
  await user.click(within(form).getByRole("button", { name: "确认不对应" }));
  expect(await within(form).findByText("写一下为什么对不上。")).toBeTruthy();
  expect(api.requestsTo("POST", endpoint(first.release_id, "match-dismissal"))).toHaveLength(0);
  await user.type(within(form).getByRole("textbox", { name: /不对应的理由/ }), "本地是自制合集");
  await user.click(within(form).getByRole("button", { name: "确认不对应" }));
  expect(await screen.findByText(/已确认不对应，不再列为待处理/)).toBeTruthy();
  const [request] = api.requestsTo("POST", endpoint(first.release_id, "match-dismissal"));
  expect(request?.body).toEqual({ source: first.source, snapshot_id: first.snapshot_id, reason: "本地是自制合集" });
  expect(request?.headers.get("Idempotency-Key")).toBeTruthy();

  // 已忽略的不算进待处理；切到“已忽略”能看到理由，撤销后回到待处理。
  const list = within(await queue());
  await user.click(await list.findByRole("link", { name: "已忽略，1 张" }));
  const dismissedList = within(await queue());
  await user.click(await dismissedList.findByRole("link", { name: /^潮线以北，纸屿，已确认不对应$/ }));
  expect(await screen.findByText(/本地是自制合集/)).toBeTruthy();
  const revertPath = /^\/api\/v1\/operations\/[^/]+\/revert$/;
  api.on("POST", revertPath, ({ path }) => {
    const response = respondToDismissalRevert(curation, path.split("/")[4] ?? "");
    return jsonResponse(response.status, response.body);
  });
  // 详情里“已确认不对应”那一条的撤销（顶部的提示里也可能有刚才那次的撤销）。
  const inline = screen.getAllByRole("button", { name: "撤销" }).find((button) => button.closest('[aria-label="提示"]') === null);
  if (inline === undefined) throw new Error("详情里应有撤销");
  await user.click(inline);
  expect(await screen.findByText("已撤销，这张专辑回到待处理。")).toBeTruthy();
  // 撤销的是确认不对应那次操作（假接口给的操作编号）。
  expect(api.requestsTo("POST", revertPath)[0]?.path).toBe("/api/v1/operations/30000000-0000-4000-8000-0000000000d1/revert");
  expect(curation.conflicts.find((item) => item.release_id === first.release_id)?.dismissal).toBeNull();
});

it("同组几个版本分不出时按组对应：先预览层级与改动，确认后写入", async () => {
  const { api, first } = setup();
  const group = first.candidates.filter((candidate) => candidate.title === "潮线以南");
  const [head] = group;
  if (head === undefined) throw new Error("种子里缺少同组候选");
  api.on("POST", endpoint(first.release_id, "external-match/preview"), () =>
    jsonResponse(200, {
      target: first.release_id,
      edition: { title: "潮线以南", artist: "纸屿", date: "1998", country: "", track_count: 8 },
      level: "release_group",
      matched_mbid: head.release_group_id,
      changes: [{ field: "title", before: "潮线以北", after: "潮线以南" }],
    }),
  );
  api.on("POST", endpoint(first.release_id, "external-match"), () =>
    jsonResponse(200, { release_id: first.release_id, entity: "release", mbid: head.external_id, operation_id: "30000000-0000-4000-8000-0000000000e1", operation_ids: ["30000000-0000-4000-8000-0000000000e1"], level: "release_group", matched_mbid: head.release_group_id, message: "" }),
  );
  const user = userEvent.setup();
  renderApp({ path: route(first.release_id) });
  await user.click(await screen.findByRole("button", { name: "按组对应：《潮线以南》" }));
  const panel = await screen.findByRole("region", { name: "按组对应" });
  expect(await within(panel).findByText(/只认到外部专辑（同组的几个版本分不出）；会改动 1 个字段。/)).toBeTruthy();
  expect(api.requestsTo("POST", endpoint(first.release_id, "external-match/preview"))[0]?.body).toEqual({ entity: "release", mbid: head.external_id });
  expect(api.requestsTo("POST", endpoint(first.release_id, "external-match"))).toHaveLength(0);
  await user.click(within(panel).getByRole("button", { name: "确认按组对应" }));
  expect(await screen.findByText(/已按组对应：只认到外部专辑/)).toBeTruthy();
  const [apply] = api.requestsTo("POST", endpoint(first.release_id, "external-match"));
  expect(apply?.body).toEqual({ entity: "release", mbid: head.external_id });
  expect(apply?.headers.get("Idempotency-Key")).toBeTruthy();
  expect(screen.getByRole("link", { name: "在操作记录里查看" })).toBeTruthy();
});

it("旧入口重定向替换当前历史项", async () => {
  setup();
  const { history } = renderApp({ path: "/settings/curation?relaxed_scope=version_uncertain" });
  await screen.findByRole("heading", { level: 1, name: "外部匹配" });
  expect(await (await tabs()).findByRole("link", { name: "放宽匹配，2 张", current: "page" })).toBeTruthy();
  expect(history.location.href).toBe("/matches?tab=relaxed&scope=version_uncertain");
  expect(history.length).toBe(1);
});
