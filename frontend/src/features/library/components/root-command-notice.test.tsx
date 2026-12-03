import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ToastProvider, ToastViewport } from "../../../shared/ui";
import type { RootCommandState } from "../hooks/use-root-commands";
import { RootCommandNotice } from "./root-command-notice";

const target = { id: "00000000-0000-4000-8000-000000000001", name: "测试目录", revision: 1 };
describe("目录停用与恢复的播放说明", () => {
  it.each(["disable", "restore"] as const)("%s 成功弹出说明播放影响", async (kind) => {
    const state: RootCommandState = { status: "succeeded", command: { kind, root: target, key: "test-key" }, result: { kind, name: target.name, root: { id: target.id, path: "safe-test-root", status: kind === "disable" ? "disabled" : "active", revision: 2 } } };
    render(
      <ToastProvider>
        <RootCommandNotice state={state} onRetry={vi.fn()} />
        <ToastViewport />
      </ToastProvider>,
    );
    const notice = await screen.findByRole("status");
    if (kind === "disable") {
      expect(notice.textContent).toContain("其中的曲目暂时无法播放");
      expect(notice.textContent).toContain("恢复后即可播放");
    } else expect(notice.textContent).toContain("其中的曲目现在可以播放");
    expect(notice.textContent).not.toContain("safe-test-root");
  });

  it("对话框里（inline）就地显示，不弹出", () => {
    const state: RootCommandState = { status: "succeeded", command: { kind: "restore", root: target, key: "test-key" }, result: { kind: "restore", name: target.name, root: { id: target.id, path: "safe-test-root", status: "active", revision: 2 } } };
    render(
      <ToastProvider>
        <section aria-label="对话框">
          <RootCommandNotice inline state={state} onRetry={vi.fn()} />
        </section>
        <ToastViewport />
      </ToastProvider>,
    );
    expect(screen.getByRole("region", { name: "对话框" }).textContent).toContain("其中的曲目现在可以播放");
    expect(screen.queryByRole("region", { name: "提示" })).toBeNull();
  });
});
