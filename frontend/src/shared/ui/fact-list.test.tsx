import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { FactList } from "./fact-list";

describe("FactList", () => {
  it.each(["plain", "ledger"] as const)("%s 用描述列表将名称和值成对呈现", (variant) => {
    const { container } = render(
      <FactList variant={variant} items={[{ label: "格式", value: "FLAC" }, { label: "曲目", value: <strong>12 首</strong> }]} />,
    );

    const rows = Array.from(container.querySelectorAll("dl > div"));
    expect(rows.map((row) => Array.from(row.children, (item) => [item.localName, item.textContent]))).toEqual([
      [["dt", "格式"], ["dd", "FLAC"]],
      [["dt", "曲目"], ["dd", "12 首"]],
    ]);
  });
});
