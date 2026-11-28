import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { sampleBody } from "../../../test/api-samples";
import { installFakeApi } from "../../../test/fake-api";
import { jsonResponse, sampleResponse } from "../../../test/http";
import { decodeReleaseDetail } from "../../catalog/api/decoders";
import { AdoptNamesButton } from "./adopt-names-button";

const release = decodeReleaseDetail(sampleBody("releases/match-names"));
const [first] = release.musicbrainz_names;
if (first === undefined) throw new Error("缺少曲名样本");
const second = { ...first, target_id: "00000000-0000-4000-8000-000000000006", revision: 7 };
const singlePath = `/api/v1/admin/curation/releases/${release.id}/adopt-name`;
const batchPath = `${singlePath}s`;
const label = "采用 MusicBrainz 的写法";
const requestOf = (name: typeof second) => ({ target_id: name.target_id, field: name.field, basis_operation_id: name.basis_operation_id, expected_revision: name.revision });

function mount(names: readonly (typeof second)[]) {
  const refresh = vi.fn();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AdoptNamesButton releaseId={release.id} names={names} label={label} refresh={refresh} />
    </QueryClientProvider>,
  );
  return { refresh, button: screen.getByRole("button", { name: label }) };
}

it.each([false, true])("选择正确的采用接口，整组=%s", async (batch) => {
  const api = installFakeApi();
  api.on("POST", singlePath, () => jsonResponse(200, { field: first.field, effective_value: first.musicbrainz_value, revision: first.revision + 1, operation_id: first.basis_operation_id }));
  api.on("POST", batchPath, () => sampleResponse("curation/adopt-names"));
  const { refresh, button } = mount(batch ? [first, second] : [first]);
  await userEvent.click(button);
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  expect(button).toHaveProperty("disabled", true);
  const requests = api.requestsTo("POST", batch ? batchPath : singlePath);
  expect(requests.map(({ body }) => body)).toEqual([batch ? { items: [requestOf(first), requestOf(second)] } : requestOf(first)]);
  expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
  expect(api.requestsTo("POST", batch ? singlePath : batchPath)).toHaveLength(0);
});

it.each([
  ["errors/adopt-names-stale", "依据已经变了，页面刷新后请再看一下。"],
  ["errors/adopt-names-revision-conflict", "写法刚变过，页面刷新后请再看一下。"],
])("409 %s 在当前对照行提示原因", async (sample, message) => {
  const api = installFakeApi();
  api.on("POST", batchPath, () => sampleResponse(sample));
  const { refresh, button } = mount([first, second]);
  await userEvent.click(button);
  expect((await screen.findByRole("alert")).textContent).toContain(message);
  expect(button).toHaveProperty("disabled", false);
  expect(refresh).not.toHaveBeenCalled();
});
