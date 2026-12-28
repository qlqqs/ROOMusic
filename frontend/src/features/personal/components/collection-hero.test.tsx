import { fireEvent, render } from "@testing-library/react";
import { expect, it } from "vitest";
import { IconCover, LikedCover } from "./collection-hero";

const artwork = { resource_id: "cover-a.png", mime: "image/png", width: 600, height: 600 };

it.each([
  { name: "我喜欢的音乐", cover: <LikedCover artwork={artwork} /> },
  { name: "播放历史", cover: <IconCover artwork={artwork} icon={<svg />} /> },
])("$name 的页头封面取 512 的缩略图，加载失败只留图标", ({ cover }) => {
  const { container } = render(cover);
  const image = container.querySelector("img");
  expect(image?.getAttribute("src")).toBe("/api/v1/artworks/cover-a.png?size=512");
  if (image !== null) fireEvent.error(image);
  expect(container.querySelector("img")).toBeNull();
  expect(container.querySelector("svg")).not.toBeNull();
});
