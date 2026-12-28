import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { conversationOf, installStewardApi, settingsOf, storedMessage } from "../test/fake-steward";
import { jsonResponse } from "../test/http";
import { renderApp } from "../test/render-app";

// 管家对话卡片（页面级）：回答里的站内引用变成标签与卡片，对不上的按文字显示，MusicBrainz 发行有缓存资料时是卡片。

const id = "00000000-0000-4000-8000-000000000001";
const album = "00000000-0000-4000-8000-0000000000a1";
const release = "00000000-0000-4000-8000-0000000000a2";
const track = "00000000-0000-4000-8000-0000000000a3";
const artist = "00000000-0000-4000-8000-0000000000a4";
const missing = "00000000-0000-4000-8000-0000000000a5";
const cached = "00000000-0000-4000-8000-0000000000b1";
const uncached = "00000000-0000-4000-8000-0000000000b2";
const art = { resource_id: "synthetic-cover", mime: "image/jpeg", width: 600, height: 600 };

const answer = [
  `推荐 [这一版](roomusic:album/${album})，[对不上的](roomusic:album/${missing}) 也提一下。`,
  "",
  "可以听这些：",
  "",
  `- [第九交响曲](roomusic:album/${album})`,
  `- [卡拉扬](roomusic:artist/${artist})。`,
  "",
  "说明：",
  "",
  `- [欢乐颂](roomusic:track/${track}) 是第四乐章`,
  "",
  "外部资料：",
  "",
  `- [Symphony No. 9](https://musicbrainz.org/release/${cached})`,
  "",
  `没有缓存的 [另一个发行](https://musicbrainz.org/release/${uncached})。`,
].join("\n");

const references = {
  albums: { [album]: { id: album, title: "第九交响曲", album_artist: "卡拉扬", year: 1963, release_count: 2, formats: ["CD"], representative_release_id: release, artwork: art } },
  releases: {},
  tracks: { [track]: { id: track, title: "欢乐颂", artist: "卡拉扬", group_id: album, release_id: release, duration_seconds: 1475, artwork: art } },
  artists: { [artist]: { id: artist, name: "卡拉扬", album_count: 12, artwork: null } },
  playlists: {},
  external_releases: {
    [cached]: { mbid: cached, title: "Symphony No. 9", artist: "Herbert von Karajan", date: "1963", country: "DE", label: "DG", track_count: 4, formats: ["Vinyl"], url: `https://musicbrainz.org/release/${cached}`, artwork: null },
  },
};

function setup() {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  installOverviewApi(api);
  installStewardApi(api, {
    settings: settingsOf({ display_name: "小蓝" }),
    conversations: [conversationOf(id, { messages: [storedMessage(1, "user", [{ type: "text", text: "推荐几张" }]), storedMessage(2, "assistant", [{ type: "text", text: answer }])] })],
  });
  api.on("POST", "/api/v1/me/steward/references", () => jsonResponse(200, references));
  return api;
}

describe("管家对话卡片", () => {
  it("回答结束后一次读取全部引用：按类去重排序", async () => {
    const api = setup();
    renderApp({ path: `/steward/${id}` });
    await waitFor(() => expect(api.requestsTo("POST", "/api/v1/me/steward/references")).toHaveLength(1));
    expect(api.requestsTo("POST", "/api/v1/me/steward/references")[0]?.body).toEqual({
      albums: [album, missing].sort(),
      artists: [artist],
      external_releases: [cached, uncached].sort(),
      tracks: [track],
    });
  });

  it("句中引用是标签：小封面加管家写的名字，读屏名带类型与副标题，点开专辑页；对不上的按文字显示", async () => {
    setup();
    renderApp({ path: `/steward/${id}` });
    const conversation = within(await screen.findByRole("region", { name: "对话" }));
    const chip = (await conversation.findAllByRole("link", { name: "专辑 第九交响曲，卡拉扬 · 1963 · CD · 2 个发行" })).find((link) => link.textContent === "这一版");
    expect(chip?.getAttribute("href")).toBe(`/albums/${album}`);
    expect(chip?.querySelector("img")?.getAttribute("src")).toBe("/api/v1/artworks/synthetic-cover?size=128");
    expect(conversation.getByText(/对不上的/)).toBeTruthy();
    expect(conversation.queryByRole("link", { name: /对不上的/ })).toBeNull();
  });

  it("每项只有一个引用的列表排成卡片：名字、副标题，专辑有播放键、艺人没有；带其他文字的列表保持列表，引用是标签", async () => {
    setup();
    renderApp({ path: `/steward/${id}` });
    const conversation = within(await screen.findByRole("region", { name: "对话" }));
    const artistLink = await conversation.findByRole("link", { name: "艺人 卡拉扬，12 张专辑" });
    const cards = within(artistLink.closest("ul") as HTMLElement);
    expect(cards.getAllByRole("listitem")).toHaveLength(2);
    expect(cards.getByRole("link", { name: /^专辑 第九交响曲/ }).textContent).toBe("第九交响曲");
    expect(cards.getByRole("button", { name: "播放《第九交响曲》" })).toBeTruthy();
    expect(cards.getAllByRole("button")).toHaveLength(1);
    const images = [...cards.getAllByRole("listitem")].flatMap((item) => [...item.querySelectorAll("img")]);
    expect(images.map((image) => image.getAttribute("src"))).toEqual(["/api/v1/artworks/synthetic-cover?size=128"]);

    const trackChip = conversation.getByRole("link", { name: "曲目 欢乐颂，卡拉扬 · 24:35" });
    expect(trackChip.textContent).toBe("欢乐颂");
    expect(trackChip.getAttribute("href")).toContain(`/albums/${album}`);
    expect(trackChip.getAttribute("href")).toContain(`track=${track}`);
    expect(trackChip.closest("li")?.textContent).toContain("是第四乐章");
  });

  it("MusicBrainz 发行：有缓存资料时是卡片，新标签页打开；没有缓存时保持外链", async () => {
    setup();
    renderApp({ path: `/steward/${id}` });
    const conversation = within(await screen.findByRole("region", { name: "对话" }));
    const card = await conversation.findByRole("link", { name: "MusicBrainz 发行 Symphony No. 9，Herbert von Karajan · 1963 · DE · DG · 4 首" });
    expect(card.getAttribute("href")).toBe(`https://musicbrainz.org/release/${cached}`);
    expect(card.getAttribute("target")).toBe("_blank");
    const plain = conversation.getByRole("link", { name: "另一个发行" });
    expect(plain.getAttribute("href")).toBe(`https://musicbrainz.org/release/${uncached}`);
  });
});
