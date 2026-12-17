import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { decodeArtistCandidatePage, type IdentityCandidateDTO, type SameExternalCandidateDTO } from "../features/governance/api/decoders";
import { governanceMessages } from "../features/governance/messages";
import { inboxMessages } from "../features/inbox/messages";
import { artistDataOf, artistTestId, seedArtist, seedArtistCandidates } from "../test/artist-data";
import { sampleBody } from "../test/api-samples";
import { installArtistsApi, installFakeApi, installFakeSession } from "../test/fake-api";
import { FakeAudio } from "../test/fake-audio";
import { catalogDataOf } from "../test/catalog-data";
import { curationDataOf } from "../test/curation-data";
import { installInboxApi } from "../test/fake-inbox";
import { governanceDataOf } from "../test/governance-data";
import { artistInboxKey } from "../test/inbox-data";
import { inboxItemPath } from "../test/inbox-setup";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

beforeEach(() => {
  vi.stubGlobal("Audio", class { constructor() { return new FakeAudio(); } });
});

const creditId = "00000000-0000-4000-8000-000000000010";
const creditDecisionPath = `/api/v1/admin/curation/verifications/${creditId}/decision`;
const creditOperationId = "30000000-0000-4000-8000-0000000000a1";

function setup() {
  const api = installFakeApi();
  const session = installFakeSession(api, { current: "curator" });
  const data = installArtistsApi(api, artistDataOf(), session);
  data.sameExternal = decodeArtistCandidatePage(sampleBody("governance/artist-candidates-same-external")).items.filter((item): item is SameExternalCandidateDTO => item.kind === "same_external");
  data.identity = decodeArtistCandidatePage(sampleBody("governance/artist-candidates-identity")).items.filter((item): item is IdentityCandidateDTO => item.kind === "identity");
  for (const item of data.sameExternal) for (const artist of item.same_external.artists) seedArtist(data, artist);
  const governance = governanceDataOf(catalogDataOf());
  installInboxApi(api, governance, curationDataOf(governance), data, session);
  return { api, data, user: userEvent.setup() };
}

it("同一外部艺人：写明没有自动合并的原因；忽略带外部编号、不带键对，卡片里撤销那次忽略", async () => {
  const { api, data, user } = setup();
  const ignorePath = /^\/api\/v1\/artists\/[^/]+\/candidate-ignore$/;
  api.on("POST", ignorePath, () => sampleResponse("governance/artist-ignore-same-external"));
  const revertPath = /^\/api\/v1\/operations\/[^/]+\/revert$/;
  api.on("POST", revertPath, () => sampleResponse("operations/artist-candidate-external-ignore-reverted"));
  const item = data.sameExternal[0];
  if (item === undefined) throw new Error("缺少同一外部艺人夹具");
  renderApp({ path: inboxItemPath(artistInboxKey(item)) });

  expect(await screen.findByText("没有自动合并：两位艺人没有唯一且一致的 MusicBrainz 对应。")).toBeTruthy();

  await user.click(screen.getByRole("button", { name: "忽略“潮岸合奏”和“山径独奏”" }));
  expect(await screen.findByText("已忽略，这两位艺人不再列出")).toBeTruthy();
  const [ignore] = api.requestsTo("POST", ignorePath);
  expect(ignore?.body).toMatchObject({ other_artist_id: "00000000-0000-4000-8000-000000000002", key_pairs: [], ignored: true, external_id: "00000000-0000-4000-8000-000000000003" });

  await user.click(screen.getByRole("button", { name: "撤销忽略：“潮岸合奏”和“山径独奏”" }));
  expect(await screen.findByText("已撤销忽略，已移回待处理")).toBeTruthy();
  expect(api.requestsTo("POST", revertPath)).toHaveLength(1);
});

it("身份建议可采纳有引用的网页建议，搁置的合并核对显示双方并可打开专辑", async () => {
  const { api, data, user } = setup();
  const exceptionId = "00000000-0000-4000-8000-000000000002";
  const acceptPath = `/api/v1/admin/curation/exceptions/${exceptionId}/accept`;
  api.on("POST", acceptPath, () => jsonResponse(200, { exception: { id: exceptionId }, operation_ids: ["30000000-0000-4000-8000-0000000000a1"] }));
  const { runtime } = renderApp({ path: inboxItemPath(`artist:identity:exception:${exceptionId}`) });

  expect(await screen.findByText("两份演出名录都使用这个署名。")).toBeTruthy();
  expect(screen.getByRole("link", { name: "https://artists.example.org/z-profile" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "采纳：港湾三重奏 的身份建议" }));
  expect(await screen.findByText("已采纳，此艺人已匹配到该外部身份")).toBeTruthy();
  const [accept] = api.requestsTo("POST", acceptPath);
  expect(accept?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
  const mergeItem = data.identity.find((item) => item.identity.kind === "verify_artist_merge");
  if (mergeItem === undefined) throw new Error("缺少合并核对夹具");
  await runtime.router.navigate({ to: "/inbox", search: { item: artistInboxKey(mergeItem) } });
  const mergeRow = (await screen.findByRole("link", { name: "山径独奏" })).closest("li");
  if (mergeRow === null) throw new Error("合并核对项缺少列表行");
  const merge = within(mergeRow);
  expect(merge.getByRole("link", { name: "潮岸合奏" })).toBeTruthy();
  expect(merge.getByRole("link", { name: "《合成专辑 山径独奏》" }).getAttribute("href")).toContain("release=00000000-0000-4000-8000-000000000008");
  expect(merge.getByRole<HTMLButtonElement>("button", { name: "是同一位，合并：山径独奏 与 潮岸合奏" }).disabled).toBe(false);
  expect(merge.getByRole<HTMLButtonElement>("button", { name: "不是同一位：山径独奏 与 潮岸合奏" }).disabled).toBe(false);


});

it("名称相近的候选说明理由，忽略后在已处理恢复，提交双方最新版本和原键对", async () => {
  const { api, data, user } = setup();
  const [pair] = seedArtistCandidates(data);
  if (pair === undefined) throw new Error("缺少名称候选夹具");
  const reason = {
    kind: "album_track_one_to_one", left_name: "B", right_name: "A",
    album_artist_name: "A", track_artist_name: "B", release_id: artistTestId(30_000),
  };
  pair.reasons = [
    reason,
    { ...reason, release_id: artistTestId(30_001) },
    { ...reason, release_id: artistTestId(30_002), album_artist_name: "B", track_artist_name: "A" },
  ];
  pair.evidence_count = 3;
  const key = artistInboxKey(pair);
  renderApp({ path: inboxItemPath(key, { category: "artist" }) });
  const first = await screen.findByText((_text, element) => element?.tagName === "LI" && element.textContent === "同一张专辑的专辑艺人写“A”，曲目艺人写“B”");
  expect(screen.getByText((_text, element) => element?.tagName === "LI" && element.textContent === "同一张专辑的专辑艺人写“B”，曲目艺人写“A”")).toBeTruthy();
  expect(first.querySelectorAll("mark")).toHaveLength(2);
  const ignoreName = `忽略“${pair.left.name}”和“${pair.right.name}”`;
  await user.click(screen.getByRole("button", { name: ignoreName }));
  expect(await screen.findByText("已忽略，这两个名称不再提示")).toBeTruthy();
  await user.click(screen.getByRole("link", { name: "已处理" }));
  await user.click(await screen.findByRole("link", { name: /已忽略（你）/ }));
  const restore = await screen.findByRole("button", { name: `恢复提示：“${pair.left.name}”和“${pair.right.name}”` });
  const left = data.details.get(pair.left.id);
  const right = data.details.get(pair.right.id);
  if (left === undefined || right === undefined) throw new Error("缺少艺人详情夹具");
  left.revision = 7;
  right.revision = 9;
  await user.click(restore);
  expect(await screen.findByText(/已恢复提示/)).toBeTruthy();
  const [ignore, restored] = api.requestsTo("POST", `/api/v1/artists/${pair.left.id}/candidate-ignore`);
  expect(restored?.body).toMatchObject({ expected_revision: 7, other_artist_id: pair.right.id, other_expected_revision: 9, key_pairs: pair.key_pairs, ignored: false });
  expect(restored?.headers.get("Idempotency-Key")).not.toBe(ignore?.headers.get("Idempotency-Key"));
});

it.each([
  ["different", "不是同一位：潮岸合奏 与 Tide Ensemble", "已确认不是同一位艺人，不再提示", "已确认不是同一位艺人"],
  ["same", "是同一位，关联外部艺人：潮岸合奏 与 Tide Ensemble", "已确认是同一位艺人，已关联到该外部艺人，署名不变", "已确认是同一位艺人"],
] as const)("署名核对提交 %s 后显示处理结果和撤销入口", async (verdict, button, handled, toast) => {
  const { api, data, user } = setup();
  api.on("POST", creditDecisionPath, () => {
    data.identity = data.identity.filter(({ identity }) => identity.kind !== "verify_artist_credit");
    return jsonResponse(200, { operation_id: creditOperationId, pending_item_id: creditId, resolution: verdict });
  });
  renderApp({ path: inboxItemPath(`artist:identity:pending:${creditId}`) });

  const decide = await screen.findByRole("button", { name: button });
  const row = decide.closest("li");
  if (row === null) throw new Error("署名核对项缺少列表行");
  const credit = within(row);
  expect(credit.getByRole("link", { name: "潮岸合奏" })).toBeTruthy();
  expect(credit.getByText("曲目艺人 · 合成专辑 潮岸合奏 track 1")).toBeTruthy();
  expect(credit.getByText("Tide Ensemble")).toBeTruthy();
  expect(credit.getByRole("link", { name: "MusicBrainz 00000000" }).getAttribute("href"))
    .toBe("https://musicbrainz.org/artist/00000000-0000-4000-8000-000000000003");
  expect(credit.getByText("仅署名位置一致")).toBeTruthy();

  await user.click(decide);
  expect((await credit.findByRole("status")).textContent).toBe(handled);
  const requests = api.requestsTo("POST", creditDecisionPath);
  expect(requests).toHaveLength(1);
  const [request] = requests;
  expect(request?.body).toEqual({ verdict, reason: expect.stringMatching(/\S/) });
  expect(request?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i);
  const notice = await screen.findByText(toast);
  const toastStatus = notice.closest("[role='status']");
  if (!(toastStatus instanceof HTMLElement)) throw new Error("核对成功提示缺少状态容器");
  expect(within(toastStatus).getByRole<HTMLButtonElement>("button", { name: "撤销" }).disabled).toBe(false);
});

it.each([
  ["already_linked", "acSameLinkLabel", "apAlreadyLinked"],
  ["stale", "acNotSameLabel", "apStale"],
] as const)("署名核对自动结案 %s 后刷新列表并显示不带撤销的提示", async (resolution, label, message) => {
  const { api, data, user } = setup();
  const m = governanceMessages["zh-CN"];
  const inbox = inboxMessages["zh-CN"];
  api.on("POST", creditDecisionPath, () => {
    data.identity = data.identity.filter(({ identity }) => identity.kind !== "verify_artist_credit");
    return jsonResponse(200, { pending_item_id: creditId, resolution });
  });
  renderApp({ path: inboxItemPath(`artist:identity:pending:${creditId}`) });

  const name = m[label](m.acSubject("潮岸合奏", "Tide Ensemble"));
  await user.click(await screen.findByRole("button", { name }));
  const notice = await screen.findByText(m[message]);
  expect(notice.closest("[role='status']")).not.toBeNull();
  expect(screen.queryByRole("button", { name: m.undo })).toBeNull();
  expect(await screen.findByRole("link", { name: inbox.tabAccessible(inbox.catArtist, "3") })).toBeTruthy();
  expect(screen.queryByRole("button", { name })).toBeNull();
});

it("撤销署名核对后，服务端恢复的身份建议可再次核对", async () => {
  const { api, data, user } = setup();
  const originalItems = data.identity;
  api.on("POST", creditDecisionPath, () => {
    data.identity = originalItems.filter(({ identity }) => identity.kind !== "verify_artist_credit");
    return jsonResponse(200, { operation_id: creditOperationId, pending_item_id: creditId, resolution: "different" });
  });
  const revertPath = `/api/v1/operations/${creditOperationId}/revert`;
  api.on("POST", revertPath, () => {
    data.identity = originalItems;
    return jsonResponse(200, {
      operation_id: "30000000-0000-4000-8000-0000000000a2",
      reverts_operation_id: creditOperationId,
      target_id: "00000000-0000-4000-8000-000000000012",
      target_type: "release",
      revision: 3,
    });
  });
  renderApp({ path: inboxItemPath(`artist:identity:pending:${creditId}`) });

  const name = "不是同一位：潮岸合奏 与 Tide Ensemble";
  await user.click(await screen.findByRole("button", { name }));
  expect(await screen.findByRole("link", { name: "艺人，3 项" })).toBeTruthy();
  await user.click(await screen.findByRole("button", { name: "撤销" }));
  expect(await screen.findByText("已撤销")).toBeTruthy();
  expect(api.requestsTo("POST", revertPath)).toHaveLength(1);
  expect(await screen.findByRole("link", { name: "艺人，4 项" })).toBeTruthy();
  const decideAgain = screen.queryByRole<HTMLButtonElement>("button", { name });
  if (decideAgain === null) throw new Error("撤销已成功且列表恢复三条建议，署名核对仍缺少判定按钮");
  await user.click(decideAgain);
  await waitFor(() => expect(api.requestsTo("POST", creditDecisionPath)).toHaveLength(2));
  const [first, second] = api.requestsTo("POST", creditDecisionPath);
  const newKey = second?.headers.get("Idempotency-Key");
  expect(newKey).toBeTruthy();
  expect(newKey).not.toBe(first?.headers.get("Idempotency-Key"));
});
