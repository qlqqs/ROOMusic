import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { installFakeApi, installFakeSession } from "../../../test/fake-api";
import { installLibraryApi, seedScan } from "../../../test/fake-library";
import { renderApp } from "../../../test/render-app";

describe("扫描详情的发起方标签", () => {
  it.each(["manual", "scheduled"] as const)("%s 只在自动发起时显示“自动”", async (trigger) => {
    const api = installFakeApi();
    installFakeSession(api, { current: "curator" });
    const library = installLibraryApi(api);
    const scan = seedScan(library, { trigger, status: "succeeded", finished_at: "2026-01-02T00:01:00Z" });
    renderApp({ path: `/settings/library/scans/${scan.id}` });

    const status = within(await screen.findByRole("region", { name: "状态" }));
    expect(status.queryByText("自动") !== null).toBe(trigger === "scheduled");
  });

  it("升级扫描在详情显示“升级后”", async () => {
    const api = installFakeApi();
    installFakeSession(api, { current: "curator" });
    const library = installLibraryApi(api);
    const scan = seedScan(library, { trigger: "upgrade", status: "succeeded", finished_at: "2026-01-02T00:01:00Z" });
    renderApp({ path: `/settings/library/scans/${scan.id}` });

    const status = within(await screen.findByRole("region", { name: "状态" }));
    expect(status.getByText("升级后")).toBeTruthy();
    expect(status.queryByText("自动")).toBeNull();
  });
});
