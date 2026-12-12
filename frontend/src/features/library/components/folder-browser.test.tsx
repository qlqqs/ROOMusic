import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { applyLocale } from "../../../shared/i18n";
import { loadApiSample, sampleBody } from "../../../test/api-samples";
import { jsonResponse, sampleResponse, stubFetch } from "../../../test/http";
import { without, withValue } from "../../../test/mutate";
import { createSessionController, SessionProvider, ViewerScopeProvider } from "../../auth";
import { libraryMessages } from "../messages";
import { FolderBrowser } from "./folder-browser";

const permissionSample = "errors/library-folder-permission-denied";
const messages = libraryMessages["zh-CN"];

afterEach(() => applyLocale("system", "zh-CN"));

describe("文件夹浏览的权限提示", () => {
  it.each([
    { name: "飞牛", response: () => sampleResponse(permissionSample), hint: messages.folderPermissionFnosHint },
    {
      name: "普通部署",
      response: () => jsonResponse(loadApiSample(permissionSample).status, without(sampleBody(permissionSample), ["error", "details", "deployment"])),
      hint: messages.folderPermissionHint("1000", "1000"),
    },
  ])("$name 在进入无权限目录时显示相应提示", async ({ response, hint }) => {
    applyLocale("zh-CN", "zh-CN");
    const path = "/shares/Music Share";
    const requests = stubFetch(({ path: requestPath }) => {
      if (requestPath === "/api/v1/library-folders") {
        const start = withValue(sampleBody("library-folders/root"), ["items"], [
          { name: path, path, selectable: true, registered: false },
        ]);
        return jsonResponse(200, start);
      }
      return response();
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const session = createSessionController({ channel: null });
    const view = render(
      <QueryClientProvider client={client}>
        <SessionProvider controller={session}>
          <ViewerScopeProvider generation={session.currentGeneration()} viewer={{ id: "00000000-0000-4000-8000-000000000002", username: "curator", role: "admin", locale: "zh-CN" }}>
            <FolderBrowser id="browse-folders" onSelect={vi.fn()} />
          </ViewerScopeProvider>
        </SessionProvider>
      </QueryClientProvider>,
    );
    try {
      fireEvent.click(await screen.findByRole("button", { name: path }));
      expect(await screen.findByText(hint)).toBeTruthy();
      expect(screen.getByText(messages.folderPermissionDenied)).toBeTruthy();
      expect(requests.at(-1)?.path).toBe(`/api/v1/library-folders?${new URLSearchParams({ path })}`);
    } finally {
      view.unmount();
      client.clear();
      session.dispose();
    }
  });
});
