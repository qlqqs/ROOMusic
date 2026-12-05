import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { Pagination, type PaginationLinkProps } from "./pagination";

const renderLink = (page: number, props: PaginationLinkProps) => <a href={`/list?page=${page}`} {...props} />;

describe("Pagination", () => {
  it("链接模式显示首末页、相邻页和读屏隐藏的省略号", () => {
    render(<Pagination label="扫描记录分页" page={5} pageCount={20} renderLink={renderLink} />);
    const nav = within(screen.getByRole("navigation", { name: "扫描记录分页" }));
    const previous = nav.getByRole("link", { name: "上一页" });
    const next = nav.getByRole("link", { name: "下一页" });
    expect(previous.getAttribute("href")).toBe("/list?page=4");
    expect(previous.getAttribute("rel")).toBe("prev");
    expect(next.getAttribute("href")).toBe("/list?page=6");
    expect(next.getAttribute("rel")).toBe("next");

    for (const page of [1, 4, 6, 20]) {
      const link = nav.getByRole("link", { name: `第 ${page} 页` });
      expect(link.textContent).toBe(String(page));
      expect(link.getAttribute("href")).toBe(`/list?page=${page}`);
      expect(link.hasAttribute("rel")).toBe(false);
    }
    expect(nav.getAllByRole("link")).toHaveLength(6);
    const gaps = nav.getAllByText("…");
    expect(gaps).toHaveLength(2);
    for (const gap of gaps) expect(gap.getAttribute("aria-hidden")).toBe("true");
  });

  it("当前页用 span 标记，读屏文字与显示数字分开", () => {
    render(<Pagination label="记录分页" page={3} pageCount={5} renderLink={renderLink} />);
    const current = screen.getByText("第 3 / 5 页").parentElement;
    expect(current?.tagName).toBe("SPAN");
    expect(current?.getAttribute("aria-current")).toBe("page");
    expect(current?.querySelector('[aria-hidden="true"]')?.textContent).toBe("3 / 5");
    expect(screen.queryByRole("link", { name: "第 3 页" })).toBeNull();
  });

  it.each([
    { page: 1, disabled: "上一页", enabled: "下一页" },
    { page: 3, disabled: "下一页", enabled: "上一页" },
  ])("第 $page 页保留不可用的 $disabled 箭头", ({ page, disabled, enabled }) => {
    render(<Pagination label="记录分页" page={page} pageCount={3} renderLink={renderLink} />);
    const arrow = screen.getByText(disabled).parentElement;
    expect(arrow?.tagName).toBe("SPAN");
    expect(arrow?.getAttribute("aria-disabled")).toBe("true");
    expect(screen.queryByRole("link", { name: disabled })).toBeNull();
    expect(screen.getByRole("link", { name: enabled }).getAttribute("href")).toBe("/list?page=2");
  });

  it("按钮模式点击页码和箭头时把目标页传给 onPageChange", async () => {
    const user = userEvent.setup();
    const onPageChange = vi.fn();
    render(<Pagination label="记录分页" page={2} pageCount={5} onPageChange={onPageChange} />);
    const nav = within(screen.getByRole("navigation", { name: "记录分页" }));
    const lastPage = nav.getByRole("button", { name: "第 5 页" });
    expect(lastPage.textContent).toBe("5");
    expect(lastPage.getAttribute("type")).toBe("button");
    expect(nav.queryByRole("button", { name: "第 2 页" })).toBeNull();
    expect(nav.queryByRole("link")).toBeNull();
    await user.click(lastPage);
    await user.click(nav.getByRole("button", { name: "上一页" }));
    await user.click(nav.getByRole("button", { name: "下一页" }));
    expect(onPageChange.mock.calls).toEqual([[5], [1], [3]]);
  });

  it("未知总数时只读当前页，hasMore 决定下一个页码和箭头是否可用", () => {
    const { rerender } = render(<Pagination label="搜索结果分页" page={5} hasMore renderLink={renderLink} />);
    const current = screen.getByText("第 5 页").parentElement;
    expect(current?.getAttribute("aria-current")).toBe("page");
    expect(current?.querySelector('[aria-hidden="true"]')?.textContent).toBe("5");
    expect(screen.getByRole("link", { name: "第 6 页" }).getAttribute("href")).toBe("/list?page=6");
    expect(screen.getByRole("link", { name: "下一页" }).getAttribute("href")).toBe("/list?page=6");

    rerender(<Pagination label="搜索结果分页" page={5} hasMore={false} renderLink={renderLink} />);
    expect(screen.queryByRole("link", { name: "第 6 页" })).toBeNull();
    expect(screen.queryByRole("link", { name: "下一页" })).toBeNull();
    expect(screen.getByText("下一页").parentElement?.getAttribute("aria-disabled")).toBe("true");
    expect(screen.getByRole("link", { name: "第 1 页" }).getAttribute("href")).toBe("/list?page=1");
  });

  it("页码超出末页时不标当前页，上一页指向末页", () => {
    render(<Pagination label="记录分页" page={9} pageCount={3} renderLink={renderLink} />);
    const nav = screen.getByRole("navigation", { name: "记录分页" });
    expect(nav.querySelector("[aria-current]")).toBeNull();
    expect(within(nav).getByRole("link", { name: "上一页" }).getAttribute("href")).toBe("/list?page=3");
    expect(within(nav).getByRole("link", { name: "第 3 页" }).getAttribute("href")).toBe("/list?page=3");
    expect(within(nav).queryByRole("link", { name: "下一页" })).toBeNull();
  });

  it.each([0, 1])("已知总数为 %i 页时不渲染分页", (pageCount) => {
    render(<Pagination label="记录分页" page={1} pageCount={pageCount} renderLink={renderLink} />);
    expect(screen.queryByRole("navigation")).toBeNull();
  });

  it("未知总数的第一页只有在有下一页时才渲染分页", () => {
    const { rerender } = render(<Pagination label="搜索结果分页" page={1} hasMore={false} renderLink={renderLink} />);
    expect(screen.queryByRole("navigation")).toBeNull();
    rerender(<Pagination label="搜索结果分页" page={1} hasMore renderLink={renderLink} />);
    expect(screen.getByRole("navigation", { name: "搜索结果分页" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "下一页" }).getAttribute("href")).toBe("/list?page=2");
  });
});
