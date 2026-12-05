import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyLocale } from ".";
import { describeError, describeFailure } from "../api";
import { formatBytes } from "../lib/bytes";
import { formatSpokenDuration } from "../lib/duration";
import { formatCount } from "../lib/number";
import { formatRelativeTime } from "../lib/time";
import { Pagination } from "../ui/pagination";

beforeEach(() => applyLocale("en", "en"));
afterEach(() => applyLocale("system", "zh-CN"));

describe("英文界面的公共文字与格式", () => {
  it("数字与文件大小按英文格式", () => {
    expect(formatCount(1234567)).toBe("1,234,567");
    expect(formatBytes(1.5 * 1024 * 1024)).toBe("1.5 MB");
  });

  it("相对时间与口语时长", () => {
    const now = Date.parse("2026-03-10T12:00:00Z");
    expect(formatRelativeTime("2026-03-10T11:59:30Z", now, "UTC")).toBe("Just now");
    expect(formatRelativeTime("2026-03-10T11:59:00Z", now, "UTC")).toBe("1 minute ago");
    expect(formatRelativeTime("2026-03-10T09:00:00Z", now, "UTC")).toBe("3 hours ago");
    expect(formatRelativeTime("2026-03-09T09:00:00Z", now, "UTC")).toBe("Yesterday");
    expect(formatRelativeTime("2026-03-07T09:00:00Z", now, "UTC")).toBe("3 days ago");
    expect(formatSpokenDuration(45 * 60)).toBe("45 min");
    expect(formatSpokenDuration(74 * 60)).toBe("1 hr 14 min");
  });

  it("报错按错误码给英文，未知错误码仍显示后端原文", () => {
    expect(describeFailure({ kind: "http", status: 401, code: "unauthorized", message: "", requestId: "" }).message).toBe("Your session has expired. Sign in again.");
    expect(describeFailure({ kind: "http", status: 409, code: "scan_running", message: "正在扫描，稍后再试", requestId: "" }).message).toBe("正在扫描，稍后再试");
    expect(describeError(new Error("boom")).message).toBe("An unknown error occurred. Refresh the page and try again.");
  });

  it("组件随语言显示英文", () => {
    render(<Pagination label="Albums" page={2} pageCount={5} renderLink={(_, props) => <a href="#" {...props} />} />);
    expect(screen.getByText("Page 2 of 5").parentElement?.getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "Previous page" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Next page" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Page 5" }).textContent).toBe("5");
  });
});
