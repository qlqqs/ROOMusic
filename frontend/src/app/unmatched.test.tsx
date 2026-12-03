import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import type { UnmatchedPageDTO } from "../features/curation/api/decoders";
import { respondToDismissalRevert } from "../test/curation-data";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { installCurationApi } from "../test/fake-curation";
import { jsonResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const releaseId = "00000000-0000-4000-8000-000000000301";
const mbid = "8b1f3c2a-1d2e-4f5a-9b6c-7d8e9f0a1b2c";
const digest = "a".repeat(64);
const endpoint = (action: string) => `/api/v1/admin/curation/releases/${releaseId}/${action}`;
const route = `/matches?tab=unmatched&release=${releaseId}`;

const item: UnmatchedPageDTO["items"][number] = {
  release_id: releaseId,
  group_id: "00000000-0000-4000-8000-000000000302",
  title: "海边的练习曲",
  artist: "雾港",
  directory: "雾港/海边的练习曲",
  source: "musicbrainz",
  status: "unmatched",
  local: { fields: { title: "海边的练习曲", catalog_number: "WH-0042" }, tracks: [] },
  reason: "", conflicts: [], candidates: [], blocked: null, skipped_sources: null, search_pages: null,
  checked_at: "2026-01-05T00:00:00Z",
  snapshot_id: null,
  file_digest: digest,
  track_count: 25,
  disc_count: 2,
  discs: [
    { position: 1, track_count: 12 },
    { position: 2, track_count: 13 },
  ],
  barcode: null,
  catalog_number: "WH-0042",
  has_disc_id: false,
  method: "catalog_number",
  mode: "album",
  fingerprint: "not_reached",
  artwork: null,
  dismissal: null,
};

function setup() {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  installOverviewApi(api);
  installCatalogApi(api);
  const curation = installCurationApi(api);
  curation.unmatched = [item];
  return { api, curation };
}

it("未匹配标签带待处理数，详情写明曲目分碟、本地编号与查询经过", async () => {
  setup();
  renderApp({ path: route });
  const tabs = within(await screen.findByRole("navigation", { name: "外部匹配" }));
  expect(await tabs.findByRole("link", { name: "未匹配，1 张", current: "page" })).toBeTruthy();
  const list = within(await screen.findByRole("region", { name: "未匹配的专辑" }));
  expect(await list.findByRole("link", { name: "海边的练习曲，雾港，2 碟 12 + 13 首，已按目录号查询，未使用声纹", current: "page" })).toBeTruthy();
  const detail = within(await screen.findByRole("article", { name: "海边的练习曲" }));
  expect(detail.getByText("2 碟 12 + 13 首")).toBeTruthy();
  expect(detail.getByText("WH-0042")).toBeTruthy();
  expect(detail.getByText("MusicBrainz 没有找到候选")).toBeTruthy();
  expect(detail.getByText(/已按目录号查询，未使用声纹/)).toBeTruthy();
});

it("点名：发行组地址不收；发行页地址先预览，确认后写入并带幂等键", async () => {
  const { api, curation } = setup();
  api.on("POST", endpoint("external-match/preview"), () =>
    jsonResponse(200, { target: releaseId, edition: { title: "Harbour Etudes", artist: "Mist Harbour", date: "2004", country: "JP", track_count: 25 }, level: "release", matched_mbid: mbid, changes: [{ field: "title" }] }),
  );
  api.on("POST", endpoint("external-match"), () => {
    curation.unmatched = [];
    return jsonResponse(200, { release_id: releaseId, entity: "release", mbid, operation_id: "30000000-0000-4000-8000-0000000000e1", operation_ids: ["30000000-0000-4000-8000-0000000000e1"], level: "release", matched_mbid: mbid, message: "" });
  });
  const user = userEvent.setup();
  renderApp({ path: route });
  const detail = within(await screen.findByRole("article", { name: "海边的练习曲" }));
  const input = detail.getByRole("textbox", { name: "MusicBrainz 发行编号或地址" });

  await user.type(input, `https://musicbrainz.org/release-group/${mbid}`);
  await user.click(detail.getByRole("button", { name: "预览" }));
  expect(detail.getByText("此处需要发行（release）编号，而不是发行组或录音编号。")).toBeTruthy();
  expect(api.requestsTo("POST", endpoint("external-match/preview"))).toHaveLength(0);

  await user.clear(input);
  await user.type(input, `https://musicbrainz.org/release/${mbid.toUpperCase()}`);
  await user.click(detail.getByRole("button", { name: "预览" }));
  const panel = within(await screen.findByRole("region", { name: "匹配到此发行" }));
  expect(panel.getByText(/将更改 1 个字段。/)).toBeTruthy();
  expect(api.requestsTo("POST", endpoint("external-match/preview"))[0]?.body).toEqual({ entity: "release", mbid });
  expect(api.requestsTo("POST", endpoint("external-match"))).toHaveLength(0);

  await user.click(panel.getByRole("button", { name: "确认匹配" }));
  expect(await screen.findByText("已匹配到此发行，封面、歌词和信息将在后台补全。")).toBeTruthy();
  const [apply] = api.requestsTo("POST", endpoint("external-match"));
  expect(apply?.body).toEqual({ entity: "release", mbid });
  expect(apply?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
});

it("确认不对应带文件摘要、不带快照；成功提示里撤销后回到待处理", async () => {
  const { api, curation } = setup();
  const revertPath = /^\/api\/v1\/operations\/[^/]+\/revert$/;
  api.on("POST", revertPath, ({ path }) => {
    const response = respondToDismissalRevert(curation, path.split("/")[4] ?? "");
    return jsonResponse(response.status, response.body);
  });
  const user = userEvent.setup();
  renderApp({ path: route });
  const detail = within(await screen.findByRole("article", { name: "海边的练习曲" }));
  await user.click(detail.getByRole("button", { name: "确认不匹配…" }));
  await user.type(detail.getByRole("textbox", { name: "不匹配的原因" }), "外部只有同名的另一张合集");
  await user.click(within(screen.getByRole("region", { name: "确认不匹配" })).getByRole("button", { name: "确认不匹配" }));
  expect(await screen.findByText("已确认不匹配，不再列为待处理；本地文件发生变化时才会重新识别。")).toBeTruthy();
  expect(api.requestsTo("POST", endpoint("match-dismissal"))[0]?.body).toEqual({ source: "musicbrainz", file_digest: digest, reason: "外部只有同名的另一张合集" });
  expect(curation.unmatched[0]?.dismissal?.reason).toBe("外部只有同名的另一张合集");

  await user.click(screen.getByRole("button", { name: "撤销" }));
  expect(await screen.findByText("已撤销，此专辑已恢复为待处理。")).toBeTruthy();
  expect(curation.unmatched[0]?.dismissal).toBeNull();
});
