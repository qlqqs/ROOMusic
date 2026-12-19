import { expect, it } from "vitest";
import { failureOf } from "../../../shared/api";
import { sampleBody } from "../../../test/api-samples";
import { installFakeApi } from "../../../test/fake-api";
import { jsonResponse, sampleResponse } from "../../../test/http";
import { withValue, without } from "../../../test/mutate";
import { fetchSourceOrders } from "./source-order";

it.each([
  { sample: "default", version: 1, ids: ["lrclib", "plugin:lyrics-demo"], identification: ["musicbrainz", "plugin:track-flat-demo"] },
  { sample: "adjusted", version: 2, ids: ["plugin:lyrics-demo", "lrclib"], identification: ["plugin:track-flat-demo", "musicbrainz"] },
])("解码 $sample 来源先后样本", async ({ sample, version, ids, identification }) => {
  const api = installFakeApi();
  api.on("GET", "/api/v1/admin/curation/source-order", () => sampleResponse(`curation/source-order/${sample}`));

  const { data } = await fetchSourceOrders();
  expect(data.items.map(({ capability }) => capability)).toEqual(["identification", "cover_art", "lyrics", "artist_image", "artist_bio", "album_description"]);
  const ident = data.items.find(({ capability }) => capability === "identification");
  expect(ident?.version).toBe(version);
  expect(ident?.sources.map(({ id }) => id)).toEqual(identification);
  const lyrics = data.items.find(({ capability }) => capability === "lyrics");
  expect(lyrics?.version).toBe(version);
  expect(lyrics?.sources.map(({ id }) => id)).toEqual(ids);
});

it("拒绝未知能力、负版本和缺少来源名的响应", async () => {
  const sample = sampleBody("curation/source-order/default");
  const api = installFakeApi();
  for (const input of [
    withValue(sample, ["items", 0, "capability"], "unknown"),
    withValue(sample, ["items", 0, "version"], -1),
    without(sample, ["items", 0, "sources", 0, "name"]),
  ]) {
    api.on("GET", "/api/v1/admin/curation/source-order", () => jsonResponse(200, input));
    const error = await fetchSourceOrders().catch((reason: unknown) => reason);
    expect(failureOf(error)).toMatchObject({ kind: "invalid_response", status: 200 });
  }
});
