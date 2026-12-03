import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { decodeArtistCandidatePage, type IdentityCandidateDTO, type SameExternalCandidateDTO } from "../features/governance/api/decoders";
import { artistDataOf, seedArtist } from "../test/artist-data";
import { sampleBody } from "../test/api-samples";
import { installArtistsApi, installFakeApi, installFakeSession } from "../test/fake-api";
import { FakeAudio } from "../test/fake-audio";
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
  return { api, data, user: userEvent.setup() };
}

it("同一外部艺人：写明没有自动合并的原因；忽略带外部编号、不带键对，卡片里撤销那次忽略", async () => {
  const { api, user } = setup();
  const ignorePath = /^\/api\/v1\/artists\/[^/]+\/candidate-ignore$/;
  api.on("POST", ignorePath, () => sampleResponse("governance/artist-ignore-same-external"));
  const revertPath = /^\/api\/v1\/operations\/[^/]+\/revert$/;
  api.on("POST", revertPath, () => sampleResponse("operations/artist-candidate-external-ignore-reverted"));
  renderApp({ path: "/artist-candidates?kind=same_external" });

  const tabs = within(await screen.findByRole("navigation", { name: "候选类别" }));
  expect(await tabs.findByRole("link", { name: "同一外部艺人，1 条", current: "page" })).toBeTruthy();
  expect(tabs.getByRole("link", { name: "身份建议，3 条" })).toBeTruthy();
  expect(screen.queryByRole("navigation", { name: "候选状态" })).toBeNull();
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
  const { api, user } = setup();
  const exceptionId = "00000000-0000-4000-8000-000000000002";
  const acceptPath = `/api/v1/admin/curation/exceptions/${exceptionId}/accept`;
  api.on("POST", acceptPath, () => jsonResponse(200, { exception: { id: exceptionId }, operation_ids: ["30000000-0000-4000-8000-0000000000a1"] }));
  renderApp({ path: "/artist-candidates?kind=identity" });

  expect(await screen.findByText("两份演出名录都使用这个署名。")).toBeTruthy();
  expect(screen.getByRole("link", { name: "https://artists.example.org/z-profile" })).toBeTruthy();
  const mergeRow = screen.getByRole("link", { name: "山径独奏" }).closest("li");
  if (mergeRow === null) throw new Error("合并核对项缺少列表行");
  const merge = within(mergeRow);
  expect(merge.getByRole("link", { name: "潮岸合奏" })).toBeTruthy();
  expect(merge.getByRole("link", { name: "《合成专辑 山径独奏》" }).getAttribute("href")).toContain("release=00000000-0000-4000-8000-000000000008");
  expect(merge.getByRole<HTMLButtonElement>("button", { name: "是同一位，合并：山径独奏 与 潮岸合奏" }).disabled).toBe(false);
  expect(merge.getByRole<HTMLButtonElement>("button", { name: "不是同一位：山径独奏 与 潮岸合奏" }).disabled).toBe(false);

  await user.click(screen.getByRole("button", { name: "采纳：港湾三重奏 的身份建议" }));
  expect(await screen.findByText("已采纳，此艺人已匹配到该外部身份")).toBeTruthy();
  const [accept] = api.requestsTo("POST", acceptPath);
  expect(accept?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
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
  renderApp({ path: "/artist-candidates?kind=identity" });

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
  renderApp({ path: "/artist-candidates?kind=identity" });

  const name = "不是同一位：潮岸合奏 与 Tide Ensemble";
  await user.click(await screen.findByRole("button", { name }));
  expect(await screen.findByRole("link", { name: "身份建议，2 条" })).toBeTruthy();
  await user.click(await screen.findByRole("button", { name: "撤销" }));
  expect(await screen.findByText("已撤销")).toBeTruthy();
  expect(api.requestsTo("POST", revertPath)).toHaveLength(1);
  expect(await screen.findByRole("link", { name: "身份建议，3 条" })).toBeTruthy();
  const decideAgain = screen.queryByRole<HTMLButtonElement>("button", { name });
  if (decideAgain === null) throw new Error("撤销已成功且列表恢复三条建议，署名核对仍缺少判定按钮");
  await user.click(decideAgain);
  await waitFor(() => expect(api.requestsTo("POST", creditDecisionPath)).toHaveLength(2));
  const [first, second] = api.requestsTo("POST", creditDecisionPath);
  const newKey = second?.headers.get("Idempotency-Key");
  expect(newKey).toBeTruthy();
  expect(newKey).not.toBe(first?.headers.get("Idempotency-Key"));
});
