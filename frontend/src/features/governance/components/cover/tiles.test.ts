import { describe, expect, it } from "vitest";
import { coverTiles } from "./tiles";

const root = "00000000-0000-4000-8000-000000000001";
const item = (path: string, width = 600, height = 600) => ({ root_id: root, path, width, height, thumbnail_url: `/api/v1/library-roots/${root}/image?path=${encodeURIComponent(path)}` });

describe("coverTiles", () => {
  it("专辑文件夹在前，子目录写成相对专辑文件夹的名字", () => {
    const tiles = coverTiles([item("Album/Scans/back.jpg"), item("Album/front a.jpg", 1600, 1600), item("Album/Scans/disc.jpg")], null);
    expect(tiles.map((tile) => [tile.name, tile.dirLabel])).toEqual([
      ["front a.jpg", "专辑文件夹"],
      ["back.jpg", "Scans/"],
      ["disc.jpg", "Scans/"],
    ]);
    expect(tiles[0]?.key).toBe(`${root}:Album/front a.jpg`);
  });

  it("本地图片排在最前，归进第一组", () => {
    const local = { key: "local:upload", name: "scan.png", dir: "", dirLabel: "", width: 800, height: 800, src: "blob:x", local: true };
    const tiles = coverTiles([item("Album/a.jpg")], local);
    expect(tiles.map((tile) => [tile.key, tile.dir])).toEqual([
      ["local:upload", "Album"],
      [`${root}:Album/a.jpg`, "Album"],
    ]);
  });

  it("没有附图时只有本地图片", () => {
    const local = { key: "local:upload", name: "scan.png", dir: "", dirLabel: "", width: 800, height: 800, src: "blob:x", local: true };
    expect(coverTiles([], local).map((tile) => tile.key)).toEqual(["local:upload"]);
  });
});
