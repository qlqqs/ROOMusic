import { createMemoryHistory, createRootRoute, createRouter, RouterContextProvider } from "@tanstack/react-router";
import { render, screen, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { ReleaseLinkList } from "./release-link-list";

it("其他发行显示缩略图，可见发行链接到对应版本，已不可见的发行只显示标题与标记", () => {
  const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory() });
  render(
    <RouterContextProvider router={router}>
      <ReleaseLinkList label="同一目录的其他发行" items={[
        { releaseId: "release-1", groupId: "group-1", title: "单碟首版", visible: true },
        { releaseId: "release-2", groupId: "group-1", title: "双碟版", visible: false },
      ]} />
    </RouterContextProvider>,
  );

  const list = within(screen.getByRole("list", { name: "同一目录的其他发行" }));
  const [first, second] = list.getAllByRole("listitem");
  if (first === undefined || second === undefined) throw new Error("缺少其他发行");
  expect(within(first).getByRole("link", { name: "单碟首版" }).getAttribute("href")).toBe("/albums/group-1?release=release-1");
  expect(within(second).getByText("双碟版")).toBeTruthy();
  expect(within(second).getByText("（已不可见）")).toBeTruthy();
  expect(within(second).queryByRole("link")).toBeNull();
  expect([first, second].map((item) => item.querySelector("[aria-hidden=true] svg") !== null)).toEqual([true, true]);
});
