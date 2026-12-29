import { describe, expect, it } from "vitest";
import { sampleBody } from "../../../../test/api-samples";
import { decodeSongPage, decodeSongQueue, type SongQueueDTO } from "./decoders";

describe("歌曲列表解码", () => {
  it.each(["tracks/list", "tracks/list-page-2"])("保留样本 %s 的内容", (name) => {
    const body = sampleBody(name);
    expect(decodeSongPage(body)).toEqual(body);
  });

  const page = decodeSongPage(sampleBody("tracks/list"));
  it.each([
    ["page_size", { ...page, items: [...page.items, ...page.items] }],
    ["total", { ...page, pagination: { ...page.pagination, total: 0, has_more: false } }],
    ["has_more", { ...page, pagination: { ...page.pagination, has_more: !page.pagination.has_more } }],
    ["文件缺失", { ...page, items: page.items.map((item) => ({ ...item, present: false })) }],
  ])("拒绝违反 %s 约束的列表", (message, body) => {
    expect(() => decodeSongPage(body)).toThrow(message);
  });
});

describe("歌曲队列解码", () => {
  it.each(["tracks/queue-list", "tracks/queue-random"])("保留样本 %s 的内容", (name) => {
    const body = sampleBody(name);
    expect(decodeSongQueue(body)).toEqual(body);
  });

  const list = decodeSongQueue(sampleBody("tracks/queue-list"));
  const random = decodeSongQueue(sampleBody("tracks/queue-random"));
  it.each<[string, SongQueueDTO]>([
    ["returned 与 items", { ...list, returned: list.returned - 1 }],
    ["returned 应为 min", { ...list, total: list.total + 1 }],
    ["truncated", { ...list, truncated: true }],
    ["seed 与 order", { ...list, seed: random.seed }],
    ["seed 与 order", { ...random, seed: null }],
    ["文件缺失", { ...list, items: list.items.map((item) => ({ ...item, present: false })) }],
  ])("拒绝违反 %s 约束的队列", (message, body) => {
    expect(() => decodeSongQueue(body)).toThrow(message);
  });
});
