import { render, screen, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { PathList } from "./path-list";

it.each([
  { kind: "file", label: "涉及的文件", paths: ["唱片/碟 1/曲目.flac", "唱片/碟 2/曲目.flac"] },
  { kind: "folder", label: "涉及的目录", paths: ["唱片/碟 1", "唱片/碟 2"] },
] satisfies { kind: "file" | "folder"; label: string; paths: string[] }[])("$label 按顺序展示原始路径，图标对读屏隐藏", ({ kind, label, paths }) => {
  render(<PathList paths={paths} kind={kind} label={label} />);

  const items = within(screen.getByRole("list", { name: label })).getAllByRole("listitem");
  expect(items.map((item) => within(item).getByRole("code").textContent)).toEqual(paths);
  expect(items.map((item) => item.querySelector("svg")?.getAttribute("aria-hidden"))).toEqual(["true", "true"]);
});
