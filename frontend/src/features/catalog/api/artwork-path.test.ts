import { expect, it } from "vitest";
import { artworkPath } from "./endpoints";

it("封面地址带档位，资源 ID 作为路径的一段编码", () => {
  expect(artworkPath("0f3c.png", 128)).toBe("/api/v1/artworks/0f3c.png?size=128");
  expect(artworkPath("0f3c.jpeg", 512)).toBe("/api/v1/artworks/0f3c.jpeg?size=512");
  expect(artworkPath("a/b?c", 1024)).toBe("/api/v1/artworks/a%2Fb%3Fc?size=1024");
});
