import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { useArtworkTint } from "./use-artwork-tint";

class FakeImage {
  static created: FakeImage[] = [];
  src = "";
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  constructor() {
    FakeImage.created.push(this);
  }
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  FakeImage.created = [];
});

it("取色读 128 的缩略图，同一张封面只读一次", () => {
  vi.stubGlobal("Image", FakeImage);
  const pixels = new Uint8ClampedArray(24 * 24 * 4).map((_, index) => [200, 40, 40, 255][index % 4] ?? 0);
  const context = { drawImage: vi.fn(), getImageData: () => ({ data: pixels }) };
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(context as unknown as null);
  const artwork = { resource_id: "tint-cover.png", mime: "image/png", width: 600, height: 600 };

  const { result } = renderHook(() => useArtworkTint(artwork));
  expect(result.current).toBeNull();
  expect(FakeImage.created.map((image) => image.src)).toEqual(["/api/v1/artworks/tint-cover.png?size=128"]);
  act(() => FakeImage.created[0]?.onload?.());
  expect(result.current).toBe("hsl(0, 45%, 90%)");

  expect(renderHook(() => useArtworkTint(artwork)).result.current).toBe("hsl(0, 45%, 90%)");
  expect(FakeImage.created).toHaveLength(1);
});
