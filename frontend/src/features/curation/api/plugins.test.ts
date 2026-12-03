import { expect, it } from "vitest";
import { decode as d, failureOf } from "../../../shared/api";
import { loadApiSample, sampleBody } from "../../../test/api-samples";
import { jsonResponse, stubFetch } from "../../../test/http";
import { withValue, without } from "../../../test/mutate";
import { decodeCurationSources } from "./decoders";
import { decodeInstalledPlugin, decodeInstalledPlugins, decodePluginPreview, deletePlugin, fetchPlugins } from "./plugins";

it("预检保留令牌、清单与完整指纹，拒绝缺少令牌、无效指纹和未知能力", () => {
  const sample = sampleBody("plugins/preview");
  expect(decodePluginPreview(sample)).toStrictEqual(sample);
  for (const input of [
    without(sample, ["preview_token"]),
    withValue(sample, ["manifest", "abi"], 2),
    withValue(sample, ["sha256"], "cf813b55b3a5"),
    withValue(sample, ["capabilities", 0], "release_lookup"),
    withValue(sample, ["manifest", "upstreams", 0, "base_url"], null),
  ]) expect(() => decodePluginPreview(input)).toThrow(d.DecodeError);
});

it("安装保留默认停用状态，拒绝无效的状态和安装时间", () => {
  const sample = sampleBody("plugins/install");
  expect(decodeInstalledPlugin(sample)).toStrictEqual(sample);
  expect(decodeInstalledPlugin(sample).enabled).toBe(false);
  for (const input of [withValue(sample, ["enabled"], "false"), without(sample, ["installed_at"])]) {
    expect(() => decodeInstalledPlugin(input)).toThrow(d.DecodeError);
  }
});

it("清单能解码 17 个上游和 9 把密钥", () => {
  const sample = decodePluginPreview(sampleBody("plugins/preview"));
  const upstreams = Array.from({ length: 17 }, (_, i) => ({ id: `upstream-${i}`, base_url: `https://fixture.example.org/${i}`, min_interval_ms: 0 }));
  const keys = Array.from("abcdefghi", (suffix, i) => ({
    name: `key_${suffix}`,
    optional: true,
    upstream: `upstream-${i}`,
    inject: { in: "header", name: "X-Fixture-Key" },
  }));
  const manifest = { ...sample.manifest, upstreams, keys };

  expect(decodePluginPreview({ ...sample, manifest }).manifest).toStrictEqual({
    ...manifest,
    keys: keys.map(({ name, optional }) => ({ name, optional })),
  });
});

it("清单保留专辑文件编号声明，拒绝非 album 范围和超过 8 条的声明", () => {
  const sample = sampleBody("plugins/file-id/preview");
  const declaration = { key: "plID", formats: ["m4a"], scope: "album" };
  expect(decodePluginPreview(sample).manifest.file_ids).toEqual([declaration]);
  const path = ["manifest", "file_ids"];
  const maximum = Array.from({ length: 8 }, (_, i) => ({ ...declaration, key: `album-id-${i}` }));
  expect(decodePluginPreview(withValue(sample, path, maximum)).manifest.file_ids).toHaveLength(8);
  for (const invalid of [[{ ...declaration, scope: "track" }], [...maximum, declaration]]) {
    expect(() => decodePluginPreview(withValue(sample, path, invalid))).toThrow(d.DecodeError);
  }
});

it("列表保留文件变动和清单无效的停用原因", () => {
  const list = sampleBody("plugins/list");
  const changed = sampleBody("plugins/hash-changed");
  const invalid = sampleBody("plugins/invalid-manifest");
  for (const input of [{ items: [] }, list, changed, invalid]) {
    expect(decodeInstalledPlugins(input)).toStrictEqual(input);
  }
  expect(decodeInstalledPlugins(changed).items[0]?.disabled_reason).toBe("hash_changed");
  expect(decodeInstalledPlugins(invalid).items[0]?.disabled_reason).toBe("invalid_manifest");
  for (const reason of [null, false, "unknown"]) {
    expect(() => decodeInstalledPlugins(withValue(changed, ["items", 0, "disabled_reason"], reason))).toThrow(d.DecodeError);
  }
});

it("插件列表保留专辑能力与搜索丢弃条数和原因", () => {
  const normal = sampleBody("plugins/album/list");
  const dropped = sampleBody("plugins/album/dropped-items");
  expect(decodeInstalledPlugins(normal)).toStrictEqual(normal);
  expect(decodeInstalledPlugins(dropped)).toStrictEqual(dropped);
  const normalPlugin = decodeInstalledPlugins(normal).items.find(({ manifest }) => manifest.id === "album-fixture");
  const droppedPlugin = decodeInstalledPlugins(dropped).items.find(({ manifest }) => manifest.id === "album-fixture");
  expect(normalPlugin?.capabilities).toEqual(["album_search", "album_tracks"]);
  expect(normalPlugin?.dropped_items).toBeUndefined();
  expect(droppedPlugin?.dropped_items).toEqual({ count: 1, first_reason: "/items/1/release_date 字段无效" });
});

it("删除接口将无响应体的 204 解码为 null", async () => {
  const sample = loadApiSample("plugins/delete");
  const requests = stubFetch(() => new Response(null, { status: sample.status }));
  await expect(deletePlugin("lyrics-demo")).resolves.toEqual({ status: 204, data: sample.body });
  expect(requests).toMatchObject([{ method: "DELETE", path: "/api/v1/admin/plugins/lyrics-demo" }]);
});

it("插件列表返回不合法的成功响应时，客户端报告 invalid_response", async () => {
  stubFetch(() => jsonResponse(200, { items: null }));
  const error = await fetchPlugins().catch((reason: unknown) => reason);
  expect(failureOf(error)).toMatchObject({ kind: "invalid_response", status: 200 });
});

it("外部源列表保留 plugin:<id> 与 upstreams，拒绝无效的上游条目", () => {
  const source = sampleBody("plugins/track-search-source");
  const builtIn = decodeCurationSources(sampleBody("curation/sources"));
  const list = { items: [...builtIn.items, source] };
  const decoded = decodeCurationSources(list);
  expect(decoded).toStrictEqual(list);
  expect(decoded.items.find(({ id }) => id === "plugin:track-flat-demo")?.upstreams).toEqual(["https://tracks.example.org/api"]);
  expect(() => decodeCurationSources({ items: [withValue(source, ["upstreams", 0], 42)] })).toThrow(d.DecodeError);
});
