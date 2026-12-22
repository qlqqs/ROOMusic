import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import { seedArtistCandidates } from "../test/artist-data";
import { claimDetail } from "../test/claim-data";
import { narrowContainer, seed as seedClaims } from "../test/claims-setup";
import { seedClaim, seedIssues } from "../test/governance-data";
import { jsonResponse } from "../test/http";
import { respondToInbox } from "../test/inbox-data";
import { inboxItemPath, setupInbox } from "../test/inbox-setup";
import { renderApp } from "../test/render-app";

const queue = () => within(screen.getByRole("region", { name: "待处理的事项" }));

it("一张发行、一个待认领旧发行或一个艺人候选各占一行，筛选计数按对象计算", async () => {
  const { governance, artists, matches } = setupInbox();
  if (matches === null) throw new Error("缺少外部匹配夹具");
  seedClaims(governance);
  governance.claims.forEach((entry, id) => { if (entry.release.title !== "Gamma Sonatas") governance.claims.delete(id); });
  artists.candidates = seedArtistCandidates(artists).slice(0, 1);
  seedIssues(governance, matches.first.release_id, { grouping: { sourceRefs: ["alpha/01.flac"] } });
  const { history } = renderApp({ path: "/inbox" });
  expect(await screen.findByRole("link", { name: /潮线以北.*5 个版本分不出.*归组/ }, { timeout: 3000 })).toBeTruthy();
  expect(queue().getAllByRole("link", { name: /^潮线以北/ })).toHaveLength(1);
  expect(queue().getByRole("link", { name: /Gamma Sonatas.*待认领/ })).toBeTruthy();
  const filters = within(screen.getByRole("navigation", { name: "类别" }));
  expect(filters.getAllByRole("link").map((link) => link.getAttribute("aria-label"))).toEqual([
    "全部，4 项", "外部来源，2 项", "归组，1 项", "待认领，1 项", "艺人，1 项",
  ]);
  await userEvent.click(filters.getByRole("link", { name: "归组，1 项" }));
  await waitFor(() => expect(queue().queryByRole("link", { name: /Gamma Sonatas/ })).toBeNull());
  expect(history.location.search).toBe("?category=grouping");
  expect(filters.getByRole("link", { name: "全部，4 项" })).toBeTruthy();
});

it("主导航和我的页使用已读取的汇总总数", async () => {
  const { api } = setupInbox();
  const { history, runtime } = renderApp({ path: "/inbox" });
  const nav = within(await screen.findByRole("navigation", { name: "主导航" }));
  const link = await nav.findByRole("link", { name: "待处理", description: /2 项待处理/ });
  expect(link.getAttribute("href")).toBe("/inbox");
  const reads = api.requestsTo("GET", "/api/v1/admin/inbox").length;
  await userEvent.click(within(await screen.findByRole("navigation", { name: "主导航" })).getByRole("link", { name: "概览" }));
  await waitFor(() => expect(history.location.pathname).toBe("/"));
  await act(async () => { await runtime.router.navigate({ to: "/me" }); });
  await waitFor(() => expect(history.location.pathname).toBe("/me"));
  const main = within(screen.getByRole("main"));
  expect((await main.findByRole("link", { name: "待处理", description: /2 项待处理/ })).getAttribute("href")).toBe("/inbox");
  expect(api.requestsTo("GET", "/api/v1/admin/inbox")).toHaveLength(reads);
});

it("宽屏详情与列表并列，J/K 清掉上一个认领目标", async () => {
  const { governance } = setupInbox();
  seedClaims(governance);
  narrowContainer(1200);
  const { history } = renderApp({ path: "/inbox" });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("link", { name: /Alpha Suites \(corrected\)/ }));
  await user.click(await screen.findByRole("radio", { name: /Alpha Suites New Rip/ }));
  expect(new URLSearchParams(history.location.search).has("target")).toBe(true);
  queue().getByRole("link", { name: /Alpha Suites \(corrected\)/ }).focus();
  await user.keyboard("j");
  expect(await screen.findByRole("heading", { name: "Gamma Sonatas" })).toBeTruthy();
  expect(new URLSearchParams(history.location.search).has("target")).toBe(false);
  await user.keyboard("k");
  expect(await screen.findByRole("heading", { name: "Alpha Suites (corrected)" })).toBeTruthy();
  expect(queue().getByRole("link", { name: /Alpha Suites \(corrected\)/, current: "page" })).toBeTruthy();
});

it("窄屏先看列表，选中后显示详情，返回时保留筛选", async () => {
  setupInbox();
  narrowContainer(600);
  const { history } = renderApp({ path: "/inbox?category=source" });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("link", { name: /^潮线以北/ }));
  expect(await screen.findByRole("heading", { name: "潮线以北" })).toBeTruthy();
  expect(screen.queryByRole("region", { name: "待处理的事项" })).toBeNull();
  await user.click(screen.getByRole("link", { name: "返回列表" }));
  await waitFor(() => expect(history.location.search).toBe("?category=source"));
  expect(await queue().findByRole("link", { name: /^潮线以北/ })).toBeTruthy();
});

it.each(["issues", "matches", "claims", "artist-candidates"])("旧页面 %s 已移除", async (pathname) => {
  const { api } = setupInbox();
  renderApp({ path: `/${pathname}` });
  expect(await screen.findByRole("heading", { name: "页面不存在" })).toBeTruthy();
  expect(api.requestsTo("GET", "/api/v1/admin/inbox")).toHaveLength(0);
});

it("打开已移出当前列表的发行仍能读取详情", async () => {
  const { matches, curation } = setupInbox();
  if (matches === null) throw new Error("缺少外部匹配夹具");
  curation.matchResults.clear();
  renderApp({ path: inboxItemPath(`release:${matches.first.release_id}`) });
  expect(await screen.findByRole("heading", { name: "潮线以北" })).toBeTruthy();
});

it("读取失败可重试，随后翻页和选中项一起写入地址", async () => {
  const { api, curation, governance, artists } = setupInbox({ seed: false });
  for (let index = 1; index <= 51; index += 1) {
    seedClaim(governance, claimDetail(index, { title: `旧发行 ${index}`, lastSeenAt: "2026-01-05T08:00:00Z" }));
  }
  let failed = false;
  api.on("GET", "/api/v1/admin/inbox", ({ path }) => {
    if (!failed) {
      failed = true;
      return jsonResponse(400, { error: { code: "invalid_input", message: "读取待处理失败" }, request_id: "inbox-failure" });
    }
    const result = respondToInbox(governance, curation, artists, new URL(path, "http://localhost").searchParams);
    return jsonResponse(result.status, result.body);
  });
  const user = userEvent.setup();
  const { history } = renderApp({ path: "/inbox?category=claim" });
  await user.click(await screen.findByRole("button", { name: "重试" }));
  const paging = within(await screen.findByRole("navigation", { name: "列表分页" }));
  await user.click(paging.getByRole("link", { name: "下一页" }));
  await user.click(await queue().findByRole("link", { name: /^旧发行 51，/ }));
  expect(await screen.findByRole("heading", { name: "旧发行 51" })).toBeTruthy();
  expect(new URLSearchParams(history.location.search).get("page")).toBe("2");
  expect(new URLSearchParams(history.location.search).get("item")).toBe(`claim:${claimDetail(51).release.id}`);
});
