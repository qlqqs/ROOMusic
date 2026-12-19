import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import type { ReleaseDescriptionDTO } from "../api/decoders";
import { AlbumDescription, type AlbumDescriptionControls } from "./album-description";

const wikipedia: ReleaseDescriptionDTO = {
  text: "这是一张在旧粮仓里录完的专辑。",
  lang: "zh",
  source: "wikipedia",
  source_url: "https://zh.wikipedia.org/wiki/%E5%A4%9C%E8%88%AA",
  license: "CC BY-SA 4.0",
  license_url: "https://creativecommons.org/licenses/by-sa/4.0/",
  citations: [],
};

function controls(overrides: Partial<AlbumDescriptionControls> = {}): AlbumDescriptionControls {
  return { save: vi.fn<AlbumDescriptionControls["save"]>().mockResolvedValue(true), saving: false, load: vi.fn<AlbumDescriptionControls["load"]>().mockResolvedValue(null), reject: vi.fn(), hidden: false, ...overrides };
}

it("只读时显示介绍与来源，来源浮层列出维基百科与许可，没有管理员操作", async () => {
  const user = userEvent.setup();
  render(<AlbumDescription description={wikipedia} controls={null} />);
  const region = within(screen.getByRole("region", { name: "专辑介绍" }));
  expect(region.getByText(wikipedia.text).getAttribute("lang")).toBe("zh-CN");
  await user.click(region.getByRole("button", { name: "介绍来源：维基百科 · CC BY-SA 4.0" }));
  const dialog = within(screen.getByRole("dialog", { name: "介绍来源" }));
  expect(dialog.getByRole("link", { name: "维基百科" }).getAttribute("href")).toBe(wikipedia.source_url);
  expect(dialog.getByRole("link", { name: "CC BY-SA 4.0" })).toBeTruthy();
  expect(dialog.queryAllByRole("button")).toHaveLength(0);
  expect(screen.queryByRole("button", { name: "介绍有误" })).toBeNull();
});

it("没有介绍时，普通用户什么都看不到，管理员只有“添加介绍”", async () => {
  const user = userEvent.setup();
  const admin = controls();
  const { rerender } = render(<AlbumDescription description={null} controls={null} />);
  expect(screen.queryByRole("region")).toBeNull();

  rerender(<AlbumDescription description={null} controls={admin} />);
  await user.click(screen.getByRole("button", { name: "添加介绍" }));
  const editor = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "介绍" });
  expect(editor.value).toBe("");
  await user.type(editor, "  新的介绍  ");
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(admin.save).toHaveBeenCalledExactlyOnceWith("新的介绍", "zh");
});

it("管理员从浮层标记“介绍有误”；已标记、还没刷新回来时不显示这段介绍", async () => {
  const user = userEvent.setup();
  const admin = controls();
  const { rerender } = render(<AlbumDescription description={wikipedia} controls={admin} />);
  await user.click(screen.getByRole("button", { name: "介绍来源：维基百科 · CC BY-SA 4.0" }));
  await user.click(within(screen.getByRole("dialog", { name: "介绍来源" })).getByRole("button", { name: "介绍有误" }));
  expect(admin.reject).toHaveBeenCalledExactlyOnceWith("zh");
  expect(screen.queryByRole("dialog")).toBeNull();

  rerender(<AlbumDescription description={wikipedia} controls={{ ...admin, hidden: true }} />);
  expect(screen.queryByText(wikipedia.text)).toBeNull();
  expect(screen.getByRole("button", { name: "添加介绍" })).toBeTruthy();
});

it("模型补全的介绍用强调色的网络搜索图标，浮层列出依据的网页", async () => {
  const user = userEvent.setup();
  const web: ReleaseDescriptionDTO = { ...wikipedia, source: "web_search", source_url: null, license: null, license_url: null, citations: [{ url: "https://music.example.org/review", title: "乐评" }] };
  render(<AlbumDescription description={web} controls={null} />);
  await user.click(screen.getByRole("button", { name: "介绍来源：网络搜索" }));
  const dialog = within(screen.getByRole("dialog", { name: "介绍来源" }));
  expect(dialog.getByRole("link", { name: "music.example.org/review" }).getAttribute("title")).toBe("乐评");
});
