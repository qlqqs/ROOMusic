import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Meter } from "./meter";

describe("Meter", () => {
  it("单值进度条向读屏提供范围、当前值和数值说明", () => {
    render(<Meter label="扫描进度" value={120} max={300} valueText="已处理 120 / 300" />);

    const progress = screen.getByRole("progressbar", { name: "扫描进度" });
    expect(progress.getAttribute("aria-valuemin")).toBe("0");
    expect(progress.getAttribute("aria-valuemax")).toBe("300");
    expect(progress.getAttribute("aria-valuenow")).toBe("120");
    expect(progress.getAttribute("aria-valuetext")).toBe("已处理 120 / 300");
  });

  it("进度未知时不提供当前值", () => {
    render(<Meter label="扫描进度" value={null} max={300} />);

    const progress = screen.getByRole("progressbar", { name: "扫描进度" });
    expect(progress.hasAttribute("aria-valuenow")).toBe(false);
  });

  it("分段计量条是一张有名称和数值说明的图", () => {
    render(<Meter label="来源分布" parts={[{ key: "tags", value: 3 }, { key: "manual", value: 1 }]} max={4} valueText="标签 3 项，手动 1 项" />);

    expect(screen.getByRole("img", { name: "来源分布：标签 3 项，手动 1 项" })).toBeTruthy();
    expect(screen.queryByRole("progressbar")).toBeNull();
  });
});
