import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { LinkSegments } from "./link-segments";

describe("LinkSegments", () => {
  it("状态控件显示数量，只有当前项带 aria-current", () => {
    render(
      <LinkSegments
        label="问题状态"
        variant="segments"
        items={[
          { key: "open", label: "待处理", count: "5", accessibleName: "待处理，5 个版本", current: true },
          { key: "reviewed", label: "已核对", count: "0", accessibleName: "已核对，0 个版本", current: false },
        ]}
        renderLink={(item, props) => <a href={item.key === "open" ? "/inbox" : "/inbox?view=done&category=reviewed"} {...props} />}
      />,
    );
    const status = within(screen.getByRole("navigation", { name: "问题状态" }));
    const current = status.getByRole("link", { name: "待处理，5 个版本", current: "page" });
    expect(current.textContent).toBe("待处理5");
    expect(status.getByRole("link", { name: "已核对，0 个版本", current: false }).getAttribute("href")).toBe("/inbox?view=done&category=reviewed");
  });

  it("标签页保留链接语义，当前页带 aria-current", () => {
    render(
      <LinkSegments
        label="外部匹配"
        variant="tabs"
        items={[
          { key: "", label: "有冲突", icon: <span>◇</span>, count: "2", accessibleName: "有冲突，2 张", current: true },
          { key: "relaxed", label: "放宽匹配", accessibleName: "放宽匹配", current: false },
        ]}
        renderLink={(item, props) => <a href={item.key === "" ? "/inbox?category=source" : `/inbox?view=done&category=${item.key}`} {...props} />}
      />,
    );
    const tabs = within(screen.getByRole("navigation", { name: "外部匹配" }));
    expect(tabs.getByRole("link", { name: "有冲突，2 张", current: "page" }).textContent).toContain("有冲突2");
    expect(tabs.getByRole("link", { name: "放宽匹配", current: false }).getAttribute("href")).toBe("/inbox?view=done&category=relaxed");
    expect(tabs.queryByRole("tab")).toBeNull();
  });

  it("停用的图标筛选仍有读屏名，没有链接地址，也不能用 Tab 聚焦", async () => {
    const user = userEvent.setup();
    render(
      <LinkSegments
        label="问题类别"
        variant="chips"
        items={[
          { key: "all", label: "全部", accessibleName: "全部", current: true },
          { key: "fields", label: "字段", count: "0", icon: <span>◇</span>, iconOnly: true, accessibleName: "字段，0 个版本", current: false, disabled: true },
          { key: "grouping", label: "归组", count: "1", icon: <span>◇</span>, iconOnly: true, accessibleName: "归组，1 个版本", current: false },
        ]}
        renderLink={(item, props) => <a href={`/inbox?category=${item.key}`} {...props} />}
      />,
    );
    const category = within(screen.getByRole("navigation", { name: "问题类别" }));
    const disabled = category.getByRole("link", { name: "字段，0 个版本" });
    expect(disabled.getAttribute("aria-disabled")).toBe("true");
    expect(disabled.hasAttribute("href")).toBe(false);
    await user.tab();
    expect(document.activeElement).toBe(category.getByRole("link", { name: "全部" }));
    await user.tab();
    expect(document.activeElement).toBe(category.getByRole("link", { name: "归组，1 个版本" }));
  });
});
