import { QueryClient } from "@tanstack/react-query";
import { expect, it } from "vitest";
import { curationKeys, curationPrivateQueries } from "../features/curation";
import { stewardPrivateQueries } from "../features/steward";
import { queryCacheSnapshot } from "./query-cache-snapshot";

it("管家与自动整理的私人查询只给条数与省略原因，查询名称使用 query 字段", () => {
  const client = new QueryClient();
  const generation = 1;
  const keys = [
    ["viewer", generation, "steward", "conversations"],
    ["viewer", generation, "steward", "conversation", "sample-id"],
    ["viewer", generation, "steward", "memories"],
    ["viewer", generation, "steward", "references", "sample-reference"],
    curationKeys.conversations(generation),
  ];
  const publicKey = curationKeys.settings(generation);
  try {
    for (const key of keys) client.setQueryData(key, { items: ["合成正文", "合成标题"] });
    client.setQueryData(publicKey, { enabled: true });
    const snapshot = queryCacheSnapshot(client, [...stewardPrivateQueries, ...curationPrivateQueries]);
    expect(snapshot).toMatchObject({ total: 6, queries: [
      ...keys.map((query) => ({ query, data_omitted: "private", count: 2 })),
      { query: publicKey, data: { enabled: true } },
    ] });
    expect(JSON.stringify(snapshot)).not.toMatch(/合成正文|合成标题|"key":/);
    expect(snapshot).not.toMatchObject({ queries: expect.arrayContaining([expect.objectContaining({ data_omitted: "private", data: expect.anything() })]) });
  } finally {
    client.clear();
  }
});
