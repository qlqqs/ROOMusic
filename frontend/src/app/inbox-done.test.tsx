import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import { albumGroup } from "../test/catalog-data";
import { releaseIssuesOf, respondToIssueReview, seedIssues } from "../test/governance-data";
import { inboxItemPath, setupInbox } from "../test/inbox-setup";
import { renderApp } from "../test/render-app";

const doneList = () => within(screen.getByRole("region", { name: "已处理的事项" }));

function reviewedRelease(context: ReturnType<typeof setupInbox>, index: number, title: string) {
  const group = albumGroup(index, { title });
  context.catalog.groups.push(group);
  const id = group.representative.id;
  seedIssues(context.governance, id, { grouping: { sourceRefs: ["synthetic/01.flac"] } });
  const grouping = releaseIssuesOf(context.governance, id)?.grouping;
  if (grouping == null) throw new Error("缺少归组问题夹具");
  expect(respondToIssueReview(context.governance, id, `review-${index}`, { expected_revision: 1, issue: "grouping", action: "review", basis: grouping.basis }).status).toBe(200);
  return id;
}

it("按已处理类别列出处理者，模型显示名称，其他管理员显示用户名", async () => {
  const context = setupInbox();
  reviewedRelease(context, 301, "管家核对的发行");
  const review = context.governance.operations.at(-1);
  if (review === undefined) throw new Error("缺少核对操作夹具");
  review.origin = { source: "chat", plan_id: null, mode: "operator" };
  context.governance.actor = { id: "00000000-0000-4000-8000-000000000099", username: "other-admin" };
  reviewedRelease(context, 302, "另一位管理员核对的发行");
  renderApp({ path: "/inbox?view=done" });
  const list = within(await screen.findByRole("region", { name: "已处理的事项" }));
  expect(await list.findByRole("link", { name: /管家核对的发行.*已核对（管家）/ })).toBeTruthy();
  expect(list.getByRole("link", { name: /另一位管理员核对的发行.*已核对（other-admin）/ })).toBeTruthy();
  expect(list.getByRole("link", { name: /远处的灯.*放宽匹配（程序）/ })).toBeTruthy();
  expect(list.getByRole("link", { name: /潮间带.*模型修正（模型 mock-model）/ })).toBeTruthy();
  expect(list.queryByRole("link", { name: /退潮以后/ })).toBeNull();
  expect(screen.queryByRole("button", { name: /批量操作/ })).toBeNull();
  await userEvent.click(screen.getByRole("link", { name: "已核对，2 项" }));
  await waitFor(() => expect(doneList().queryByRole("link", { name: /潮间带/ })).toBeNull());
  expect(screen.queryByRole("button", { name: /批量操作/ })).toBeNull();
});

it("在已处理取消自己的核对，提示可撤销，问题重新进入待处理", async () => {
  const context = setupInbox({ seed: false });
  const id = reviewedRelease(context, 301, "核对过的发行");
  renderApp({ path: inboxItemPath(`release:${id}`, { view: "done", category: "reviewed" }) });
  expect(await screen.findByRole("link", { name: /核对过的发行.*已核对（你）/ })).toBeTruthy();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "取消核对：归组冲突" }));
  expect(await screen.findByText("已取消“归组冲突”的核对")).toBeTruthy();
  expect(context.api.requestsTo("POST", `/api/v1/releases/${id}/issue-review`)[0]?.body).toMatchObject({ expected_revision: 2, issue: "grouping", action: "unreview" });
  await user.click(await screen.findByRole("link", { name: "待处理，1 项" }));
  expect(await screen.findByRole("link", { name: /核对过的发行.*归组/ })).toBeTruthy();
});

it("放宽匹配详情只读取所选发行，撤销对应使用该次的操作编号", async () => {
  const { api, curation, matches } = setupInbox();
  const relaxed = curation.relaxed.find((item) => item.release_id === matches?.next.release_id);
  if (relaxed === undefined) throw new Error("缺少放宽匹配夹具");
  renderApp({ path: inboxItemPath(`release:${relaxed.release_id}`, { view: "done", category: "relaxed" }) });
  expect(await screen.findByText("条码不一致")).toBeTruthy();
  expect(api.requestsTo("GET", "/api/v1/admin/curation/relaxed-matches").some(({ path }) => path.includes(`release_id=${relaxed.release_id}`))).toBe(true);
  await userEvent.click(screen.getByRole("button", { name: "撤销对应" }));
  expect(await screen.findByText("已撤销对应，这张专辑会重新识别。")).toBeTruthy();
  expect(api.requestsTo("POST", `/api/v1/operations/${relaxed.operation_id}/revert`)).toHaveLength(1);
});

it("模型修正显示出处，逐项撤销与整张撤销使用各自的接口", async () => {
  const { api, curation } = setupInbox();
  const album = curation.corrections.items.find((item) => item.title === "潮间带");
  const field = album?.fields[0];
  if (album === undefined || field === undefined) throw new Error("缺少模型修正夹具");
  album.fields.push({ ...field, field: "title", before: "潮间带 (Original)", after: "潮间带", operation_id: "00000000-0000-4000-8000-000000000301" });
  renderApp({ path: inboxItemPath(`release:${album.release_id}`, { view: "done", category: "corrected" }) });
  const user = userEvent.setup();
  const source = await screen.findByRole("button", { name: "专辑艺人的出处" });
  await user.click(source);
  expect(await screen.findByText("合成歌手/潮间带/01.flac", { exact: true })).toBeTruthy();
  await user.keyboard("{Escape}");
  expect(document.activeElement).toBe(source);
  const row = source.closest("li");
  if (row === null) throw new Error("缺少修正条目");
  await user.click(within(row).getByRole("button", { name: "撤销这一项" }));
  expect(await screen.findByText("已撤销这一项修正。")).toBeTruthy();
  expect(api.requestsTo("POST", `/api/v1/operations/${field.operation_id}/revert`)).toHaveLength(1);
  expect(api.requestsTo("GET", "/api/v1/admin/curation/corrections").some(({ path }) => path.includes(`release_id=${album.release_id}`))).toBe(true);
  await user.click(screen.getByRole("button", { name: "全部撤销" }));
  const dialog = await screen.findByRole("dialog", { name: "撤销此专辑的模型修正？" });
  await user.click(within(dialog).getByRole("button", { name: "撤销" }));
  await waitFor(() => expect(album.fields.every((item) => !item.active)).toBe(true));
  expect(api.requestsTo("POST", "/api/v1/admin/curation/corrections/revert")[0]?.body).toEqual({ scope: "release", release_id: album.release_id });
});

it("撤销全部模型修正分页进行：同一个幂等键带游标续页，做完提示总数", async () => {
  const { api, curation } = setupInbox();
  const first = curation.corrections.items.find((item) => item.fields.some((entry) => entry.active));
  if (first === undefined) throw new Error("缺少生效的修正夹具");
  curation.corrections.items.push({ ...first, release_id: "00000000-0000-4000-8000-00000000c0f2" }, { ...first, release_id: "00000000-0000-4000-8000-00000000c0f3" });
  curation.corrections.revertPage = 1;
  renderApp({ path: "/inbox?view=done&category=corrected" });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "模型修正的批量操作" }));
  await user.click(await screen.findByRole("menuitem", { name: /^撤销全部模型修正/ }));
  const dialog = await screen.findByRole("dialog", { name: "撤销全部模型修正？" });
  await user.click(within(dialog).getByRole("button", { name: "撤销" }));
  expect(await screen.findByText(/撤销 3 次修正/)).toBeTruthy();
  const requests = api.requestsTo("POST", "/api/v1/admin/curation/corrections/revert");
  expect(requests.map(({ body }) => body)).toEqual([{ scope: "all" }, { scope: "all", cursor: "1" }, { scope: "all", cursor: "2" }]);
  expect(new Set(requests.map(({ headers }) => headers.get("Idempotency-Key"))).size).toBe(1);
  expect(curation.corrections.items.every((item) => item.fields.every((entry) => !entry.active))).toBe(true);
});

it.each([
  ["corrected", "模型修正", "/api/v1/admin/curation/corrections/revert", "撤销全部模型修正？"],
  ["relaxed", "放宽匹配", "/api/v1/admin/curation/relaxed-matches/revert", "撤销全部放宽规则匹配？"],
] as const)("批量撤销只出现在已处理的 %s 筛选", async (category, label, path, title) => {
  const { api } = setupInbox();
  renderApp({ path: "/inbox" });
  const user = userEvent.setup();
  expect(screen.queryByRole("button", { name: /批量操作/ })).toBeNull();
  await user.click(await screen.findByRole("link", { name: "已处理" }));
  const filter = await screen.findByRole("link", { name: new RegExp(`^${label}，\\d+ 项$`) });
  expect(screen.queryByRole("button", { name: /批量操作/ })).toBeNull();
  await user.click(filter);
  await user.click(await screen.findByRole("button", { name: `${label}的批量操作` }));
  await user.click(await screen.findByRole("menuitem", { name: new RegExp(`^撤销全部${label}`) }));
  const dialog = await screen.findByRole("dialog", { name: title });
  await user.click(within(dialog).getByRole("button", { name: "撤销" }));
  await waitFor(() => expect(api.requestsTo("POST", path)[0]?.body).toEqual({ scope: "all" }));
  expect(api.requestsTo("POST", path)[0]?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
  expect(api.requestsTo("GET", "/api/v1/admin/inbox").some(({ path: requestPath }) => requestPath.includes(`category=${category}`))).toBe(true);
});
