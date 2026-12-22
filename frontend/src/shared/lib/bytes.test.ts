import { describe, expect, it } from "vitest";
import { formatBytes, utf8ByteLength } from "./bytes";

describe("formatBytes", () => {
  it.each([
    [0, "0 B"], [1, "1 B"], [1023, "1,023 B"], [1024, "1.0 KB"], [1536, "1.5 KB"],
    [10 * 1024, "10 KB"], [320 * 1024, "320 KB"], [1024 ** 2, "1.0 MB"],
    [1.5 * 1024 ** 3, "1.5 GB"], [1024 ** 4, "1.0 TB"], [10 * 1024 ** 4, "10 TB"],
    [9.96 * 1024, "10 KB"], [1023.6 * 1024, "1.0 MB"],
    [-1, "—"], [Number.NaN, "—"], [Number.POSITIVE_INFINITY, "—"], [Number.NEGATIVE_INFINITY, "—"],
  ])("%s → %s", (input, expected) => expect(formatBytes(input)).toBe(expected));
});

describe("utf8ByteLength", () => {
  it("按 UTF-8 字节计算：英文 1 字节、中文 3 字节、emoji 4 字节", () => {
    expect(utf8ByteLength("abc")).toBe(3);
    expect(utf8ByteLength("密码")).toBe(6);
    expect(utf8ByteLength("😀")).toBe(4);
    expect(utf8ByteLength("")).toBe(0);
  });
});
