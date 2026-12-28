import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { ArtistFace } from "./artist-face";

it.each([undefined, 48])("小头像（边长 %s）取 128 的缩略图，加载失败显示首字", (size) => {
  render(<ArtistFace name="glenn gould" image="portrait.jpeg" {...(size === undefined ? {} : { size })} />);
  const image = screen.getByAltText("");
  expect(image.getAttribute("src")).toBe("/api/v1/artworks/portrait.jpeg?size=128");
  fireEvent.error(image);
  expect(screen.queryByAltText("")).toBeNull();
  expect(screen.getByText("G")).toBeTruthy();
});
