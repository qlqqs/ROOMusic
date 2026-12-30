import { describe, expect, it } from "vitest";
import { formatCount, formatScanPercent, formatTokens } from "./number";

describe("formatCount", () => {
  it("加千位分隔符", () => {
    expect(formatCount(0)).toBe("0");
    expect(formatCount(1234567)).toBe("1,234,567");
  });
});

describe("formatScanPercent", () => {
  it.each([
    [0, "0.0000%"],
    [5.0001, "5.0001%"],
    [35.1234, "35.1234%"],
    [49.65, "49.6500%"],
    [100, "100.0000%"],
  ])("扫描进度 %f 显示为 %s", (percent, text) => {
    expect(formatScanPercent(percent)).toBe(text);
  });
});

describe("formatTokens", () => {
  it.each([
    [0, "0"],
    [999, "999"],
    [1_000, "1K"],
    [1_500, "1.5K"],
    [999_940, "999.9K"],
    [999_960, "1M"],
    [10_000_000, "10M"],
    [999_940_000, "999.9M"],
    [999_960_000, "1B"],
    [1_250_000_000, "1.3B"],
    [1_000_000_000_000, "1000B"],
  ])("%i 写成 %s", (tokens, text) => {
    expect(formatTokens(tokens)).toBe(text);
  });
});
