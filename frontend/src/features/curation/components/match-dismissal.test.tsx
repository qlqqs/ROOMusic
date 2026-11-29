import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";
import { sampleBody } from "../../../test/api-samples";
import { installFakeApi } from "../../../test/fake-api";
import { jsonResponse, sampleResponse } from "../../../test/http";
import { ToastProvider, ToastViewport } from "../../../shared/ui";
import { createSessionController, SessionProvider, ViewerScopeProvider } from "../../auth";
import { decodeConflictPage, decodeReleaseMatchResults } from "../api/decoders";
import { ConflictDetail } from "./conflict-detail";
import { ReleaseMatchResults } from "./release-match-results";

const [openConflict] = decodeConflictPage(sampleBody("curation/conflicts")).items;
const [result] = decodeReleaseMatchResults(sampleBody("curation/match-results-dismissed")).results;
const [candidate] = result?.candidates ?? [];
if (openConflict === undefined || result?.dismissal == null || candidate === undefined) {
  throw new Error("缺少匹配冲突样本");
}
const { dismissal } = result;
const releaseId = openConflict.release_id;
const resultsPath = `/api/v1/admin/curation/releases/${releaseId}/match-results`;

function mount(children: ReactNode) {
  const controller = createSessionController({ channel: null });
  const viewer = { id: releaseId, username: "curator", role: "admin" as const };
  const root = createRootRoute({
    component: () => (
      <>
        {children}
        <ToastViewport />
      </>
    ),
  });
  const router = createRouter({ routeTree: root, history: createMemoryHistory() });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <SessionProvider controller={controller}>
        <ViewerScopeProvider viewer={viewer} generation={controller.currentGeneration()}>
          <ToastProvider>
            <RouterProvider router={router} />
          </ToastProvider>
        </ViewerScopeProvider>
      </SessionProvider>
    </QueryClientProvider>,
  );
}

it("发行详情的已确认不对应状态显示在摘要和冲突行，撤销前隐藏候选", async () => {
  const api = installFakeApi();
  const refresh = vi.fn();
  const revertPath = `/api/v1/operations/${dismissal.operation_id}/revert`;
  let reverted = false;
  api.on("GET", resultsPath, () => jsonResponse(200, { recheckable: true, results: [{ ...result, dismissal: reverted ? null : dismissal }] }));
  api.on("POST", revertPath, () => {
    reverted = true;
    return sampleResponse("operations/link-reverted");
  });
  mount(<ReleaseMatchResults releaseId={releaseId} refresh={refresh} />);

  const summary = await screen.findByText("外部识别");
  expect(summary.closest("summary")?.textContent).toContain("已确认不对应 · MusicBrainz");
  await userEvent.click(summary);
  const row = await screen.findByRole("listitem");
  expect(within(row).getByText("已确认不对应")).toBeTruthy();
  expect(within(row).queryByText(candidate.title)).toBeNull();
  expect(within(row).queryByRole("button", { name: /选这一版/ })).toBeNull();
  await userEvent.click(within(row).getByRole("button", { name: "撤销确认不对应" }));

  expect(await screen.findByRole("button", { name: /选这一版/ })).toBeTruthy();
  expect(api.requestsTo("POST", revertPath)).toHaveLength(1);
  expect(refresh).toHaveBeenCalledOnce();
  await waitFor(() => expect(summary.closest("summary")?.textContent).toContain("有冲突 · MusicBrainz"));
});

it("仅详情接口返回 dismissal 时仍显示已确认不对应并禁用候选写入", async () => {
  const api = installFakeApi();
  const second = { ...candidate, external_id: "00000000-0000-4000-8000-000000000099", country: "JP" };
  const candidates = [candidate, second];
  const item = { ...openConflict, source: result.source, snapshot_id: result.snapshot_id, dismissal: null, candidates };
  api.on("GET", resultsPath, () => jsonResponse(200, { recheckable: true, results: [{ ...result, candidates }] }));
  api.on("GET", `/api/v1/releases/${releaseId}`, () => sampleResponse("releases/match-names"));
  mount(<ConflictDetail releaseId={releaseId} item={item} refresh={vi.fn()} onNext={undefined} />);

  expect(await screen.findByText("已确认不对应")).toBeTruthy();
  expect(screen.getByText(new RegExp(dismissal.reason))).toBeTruthy();
  expect(screen.getByRole("button", { name: "撤销" })).toHaveProperty("disabled", false);
  const group = screen.getByRole("button", { name: /按组对应/ });
  expect(group).toHaveProperty("disabled", true);
  const expand = screen.queryByRole("button", { name: /展开.*2 个版本/ });
  if (expand !== null) await userEvent.click(expand);
  const picks = screen.getAllByRole("button", { name: /选这一版/ });
  expect(picks).toHaveLength(2);
  for (const pick of picks) expect(pick).toHaveProperty("disabled", true);
});
