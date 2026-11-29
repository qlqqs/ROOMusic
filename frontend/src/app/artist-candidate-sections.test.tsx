import { screen, within } from "@testing-library/react";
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
  expect(tabs.getByRole("link", { name: "身份建议，5 条" })).toBeTruthy();
  expect(screen.queryByRole("navigation", { name: "候选状态" })).toBeNull();
  expect(await screen.findByText("没有自动合并：两位艺人缺少唯一且一致的 MusicBrainz 对应")).toBeTruthy();

  await user.click(screen.getByRole("button", { name: "忽略“潮岸合奏”和“山径独奏”" }));
  expect(await screen.findByText("已忽略，这两位不再列出。")).toBeTruthy();
  const [ignore] = api.requestsTo("POST", ignorePath);
  expect(ignore?.body).toMatchObject({ other_artist_id: "00000000-0000-4000-8000-000000000002", key_pairs: [], ignored: true, external_id: "00000000-0000-4000-8000-000000000003" });

  await user.click(screen.getByRole("button", { name: "撤销忽略：“潮岸合奏”和“山径独奏”" }));
  expect(await screen.findByText("已撤销忽略，回到待处理。")).toBeTruthy();
  expect(api.requestsTo("POST", revertPath)).toHaveLength(1);
});

it("身份建议：网页查证的建议给出依据与引用，可以采纳；拿不准与搁置的核对写明状态并能打开专辑", async () => {
  const { api, user } = setup();
  const acceptPath = "/api/v1/admin/curation/exceptions/00000000-0000-4000-8000-000000000006/accept";
  api.on("POST", acceptPath, () => jsonResponse(200, { exception: { id: "00000000-0000-4000-8000-000000000006" }, operation_ids: ["30000000-0000-4000-8000-0000000000a1"] }));
  renderApp({ path: "/artist-candidates?kind=identity" });

  expect(await screen.findByText("两份演出名录都使用这个署名。")).toBeTruthy();
  expect(screen.getByRole("link", { name: "https://artists.example.org/z-profile" })).toBeTruthy();
  expect(screen.getAllByText(/两位是否合并 · 模型判断已搁置/)).toHaveLength(1);
  expect(screen.getAllByRole("link", { name: /打开《合成专辑 山径独奏》/ }).map((link) => link.getAttribute("href"))).toContainEqual(expect.stringContaining("release=00000000-0000-4000-8000-000000000011"));

  await user.click(screen.getByRole("button", { name: "采纳：港湾三重奏 的身份建议" }));
  expect(await screen.findByText("已采纳，这位艺人对应到这个外部身份。")).toBeTruthy();
  const [accept] = api.requestsTo("POST", acceptPath);
  expect(accept?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
});
