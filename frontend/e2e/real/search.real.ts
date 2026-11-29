import { mkdir, rm } from "node:fs/promises";
import { join } from "node:path";
import { expect, test } from "@playwright/test";
import { decodeCatalogState } from "../../src/features/catalog/api/decoders";
import { decodeTrackResults } from "../../src/features/search/api/decoders";
import { decodeFavoriteTracksPage } from "../../src/features/personal/api/decoders";
import { decode as d } from "../../src/shared/api";
import { body, fixtureRoot, login, mediaState, observeMedia, origin, prepareLibrary, scan, syntheticWav, writeStableFixture } from "./support";

// 只解码实播断言需要的协议字段，不从媒体 URL 推断曲目身份。
const decodePlayback = d.defineDecoder(d.object({
  zones: d.array(d.object({
    current: d.nullable(d.object({ track: d.object({ track_id: d.uuid() }) })),
    stream: d.nullable(d.object({ url: d.string() })),
  }), { max: 10_000 }),
}));

const folder = join(fixtureRoot, "search-normalization");
const examples = [
  { title: "愛與樂章", q: "爱与乐章", file: "traditional.wav", fill: 91 },
  { title: "ABC123", q: "ＡＢＣ１２３", file: "width.wav", fill: 92 },
];

test.describe("真实搜索规范化", () => {
  test.beforeAll(async ({ request }) => {
    await prepareLibrary(request);
    await mkdir(folder, { recursive: true });
    for (const item of examples) await writeStableFixture(join(folder, item.file), syntheticWav({ title: item.title, album: "搜索规范化实播", artist: "合成演奏者" }, item.fill, 12));
    await scan(request);
    // 新库回填可能与扫描交错，只有原子发布后才断言规范化命中。
    await expect.poll(async () => decodeCatalogState(await body(await request.get("/api/v1/catalog/status"))).search_mode, { timeout: 30_000 }).toBe("normalized");
  });
  test.afterAll(async ({ request }) => {
    await login(request);
    await rm(folder, { recursive: true, force: true });
    await scan(request);
  });
  for (const item of examples) {
    test(`${item.q} 找到 ${item.title} 并收藏持久化、从结果实播`, async ({ page }) => {
      await login(page.request);
      const result = decodeTrackResults(await body(await page.request.get(`/api/v1/search?type=tracks&q=${encodeURIComponent(item.q)}`)));
      expect(result.catalog_state.search_mode).toBe("normalized");
      const hit = result.items.find((track) => track.title === item.title);
      expect(hit).toBeDefined();
      expect(result.items.map((track) => track.title)).not.toContain(examples.find((other) => other.file !== item.file)?.title);
      const empty = decodeTrackResults(await body(await page.request.get("/api/v1/search?type=tracks&q=SEARCH_NO_MATCH_987654321")));
      expect(empty.items).toEqual([]);
      expect(empty.pagination.total).toBe(0);
      if (hit === undefined) throw new Error("没有找到合成搜索曲目");
      await body(await page.request.delete(`/api/v1/me/favorites/tracks/${hit.track_id}`, { headers: { Origin: origin } }));
      await observeMedia(page);
      await page.goto(`/search?q=${encodeURIComponent(item.q)}`);
      const row = page.getByRole("row").filter({ has: page.getByText(item.title, { exact: true }) });
      const heart = row.getByRole("button", { name: `收藏《${item.title}》`, exact: true });
      await expect(heart).toHaveAttribute("aria-pressed", "false");
      // 行内按钮只在行悬停时接收指针；结果行刚渲染时可能还在移动，悬停落空就重新悬停再点。
      // 点击失败时没有触发，重试不会重复切换收藏。
      await expect(async () => {
        await row.hover();
        await heart.click({ timeout: 2_000 });
      }).toPass();
      await expect(heart).toHaveAttribute("aria-pressed", "true");
      // 等服务端读回落盘结果，不能只把乐观心形当作成功；刷新后仍在搜索页验证。
      await expect.poll(async () => decodeFavoriteTracksPage(await body(await page.request.get("/api/v1/me/favorites/tracks"))).items.map((entry) => entry.track.track_id)).toContain(hit.track_id);
      await page.reload();
      await expect(heart).toHaveAttribute("aria-pressed", "true");
      await expect(heart).toBeEnabled();
      await expect(async () => {
        await row.hover();
        await row.getByRole("button", { name: /^播放 / }).click({ timeout: 2_000 });
      }).toPass();
      // 点击时先在手势里放 0.1 秒静音解锁自动播放；等元素换上播放区的流再核对。
      const streamPattern = /^\/api\/v1\/me\/playback\/zones\/[^/]+\/streams\//;
      await expect.poll(async () => {
        const state = await mediaState(page);
        // 切换时元素的地址会先清空，空地址和静音都还不是播放区的流。
        return state === null || state.src === "" || state.src.startsWith("data:") ? "" : new URL(state.src).pathname;
      }).toMatch(streamPattern);
      await expect.poll(async () => (await mediaState(page))?.paused).toBe(false);
      await expect.poll(async () => (await mediaState(page))?.time).toBeGreaterThan(0);
      const media = await mediaState(page);
      if (media === null) throw new Error("没有原生媒体正在播放");
      const streamPath = new URL(media.src).pathname;
      expect(streamPath).toMatch(streamPattern);
      await expect.poll(async () => {
        const playback = decodePlayback(await body(await page.request.get("/api/v1/me/playback")));
        return playback.zones.find((zone) => zone.stream?.url === streamPath)?.current?.track.track_id;
      }).toBe(hit.track_id);
      expect(await page.evaluate((src) => window.playbackTestEvents.some((event) => event.type === "playing" && event.src === src), media.src)).toBe(true);
    });
  }
});
