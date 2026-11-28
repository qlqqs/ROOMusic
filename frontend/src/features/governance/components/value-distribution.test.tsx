import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ValueDistribution } from "./value-distribution";

const values = ["CD", "Vinyl", "SACD"];

describe("ValueDistribution", () => {
  it("有逐值曲目数时显示比例、图例和完整读屏名，零首标为来自目录名", () => {
    render(<ValueDistribution values={values} counts={[3, 1, 0]} />);
    const bar = screen.getByRole("img", { name: "各曲目的值：CD：3 首，Vinyl：1 首，SACD：来自目录名" });
    expect(Array.from(bar.querySelectorAll("span"), (segment) => segment.style.width)).toEqual(["75%", "25%"]);
    expect(screen.getByText("3 首")).toBeTruthy();
    expect(screen.getByText("1 首")).toBeTruthy();
    expect(screen.getByText("目录名")).toBeTruthy();
  });

  it.each([
    { kind: "null", counts: null },
    { kind: "缺失", counts: undefined },
    { kind: "长度不一致", counts: [1, 2] },
  ])("曲目数为 $kind 时只列各值的标签", ({ counts }) => {
    render(<ValueDistribution values={values} counts={counts} />);
    expect(screen.queryByRole("img")).toBeNull();
    const tags = within(screen.getByRole("list", { name: "各曲目的值" }));
    expect(tags.getAllByRole("listitem").map((tag) => tag.textContent)).toEqual(values);
  });
});
