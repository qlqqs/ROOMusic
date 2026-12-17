import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";
import { applyLocale } from "../../../shared/i18n";
import { loadApiSample, sampleBody } from "../../../test/api-samples";
import { jsonResponse, sampleResponse, stubFetch } from "../../../test/http";
import { without } from "../../../test/mutate";
import { createSessionController, SessionProvider, ViewerScopeProvider } from "../../auth";
import { libraryMessages } from "../messages";
import { FolderBrowser } from "./folder-browser";

const permissionSample = "errors/library-folder-permission-denied";
const messages = libraryMessages["zh-CN"];
const foldersPath = "/api/v1/library-folders";
const startFolder = {
  path: "/", parent: null, can_go_up: false, registered: false, selectable: false, truncated: false,
  deployment: "docker", empty: false, items: [{ name: "music", path: "/music", registered: false, selectable: true }],
};

function renderBrowser(rootId?: string) {
  applyLocale("zh-CN", "zh-CN");
  const onSelect = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const session = createSessionController({ channel: null });
  const view = render(
    <QueryClientProvider client={client}>
      <SessionProvider controller={session}>
        <ViewerScopeProvider generation={session.currentGeneration()} viewer={{ id: "00000000-0000-4000-8000-000000000002", username: "curator", role: "admin", locale: "zh-CN" }}>
          <FolderBrowser id="browse-folders" onSelect={onSelect} {...(rootId === undefined ? {} : { rootId })} />
        </ViewerScopeProvider>
      </SessionProvider>
    </QueryClientProvider>,
  );
  onTestFinished(() => {
    view.unmount();
    client.clear();
    session.dispose();
  });
  return onSelect;
}

afterEach(() => applyLocale("system", "zh-CN"));

describe("找不到音乐文件夹的说明", () => {
  it.each([
    { deployment: "fnos", hint: messages.missingFolderFnos, otherHint: messages.missingFolderDocker },
    { deployment: "docker", hint: messages.missingFolderDocker, otherHint: messages.missingFolderFnos },
  ])("$deployment 在起点只展开本部署方式的说明", async ({ deployment, hint, otherHint }) => {
    stubFetch(() => jsonResponse(200, { ...startFolder, deployment }));
    renderBrowser();
    const summary = await screen.findByText(messages.missingFolder);
    expect(summary.closest("details")?.open).toBe(true);
    expect(screen.getByText(hint)).toBeTruthy();
    expect(screen.queryByText(otherHint)).toBeNull();
  });

  it.each([
    { empty: true, message: messages.emptyFolder, otherMessage: messages.noSubfolders },
    { empty: false, message: messages.noSubfolders, otherMessage: messages.emptyFolder },
  ])("进入没有子文件夹的位置（empty: $empty）显示对应状态，仍可选择", async ({ empty, message, otherMessage }) => {
    const folder = "/music";
    stubFetch(({ path }) => path === foldersPath
      ? jsonResponse(200, startFolder)
      : jsonResponse(200, { ...startFolder, path: folder, parent: "/", can_go_up: true, selectable: true, empty, items: [] }));
    const onSelect = renderBrowser();
    fireEvent.click(await screen.findByRole("button", { name: "music" }));
    expect(await screen.findByText(message)).toBeTruthy();
    expect(screen.queryByText(otherMessage)).toBeNull();
    expect(screen.getByText(messages.missingFolder).closest("details")?.open).toBe(empty);
    fireEvent.click(screen.getByRole("button", { name: messages.selectPath(folder) }));
    expect(onSelect).toHaveBeenCalledWith(folder);
  });

  it("限定在音乐目录内浏览时不显示添加目录的说明", async () => {
    const rootId = "00000000-0000-4000-8000-000000000001";
    const requests = stubFetch(() => sampleResponse("library-folders/child"));
    renderBrowser(rootId);
    expect(await screen.findByRole("button", { name: "album" })).toBeTruthy();
    expect(screen.queryByText(messages.missingFolder)).toBeNull();
    expect(requests[0]?.path).toBe(`${foldersPath}?root_id=${rootId}`);
  });
});

describe("文件夹浏览的权限提示", () => {
  it.each([
    { name: "飞牛", response: () => sampleResponse(permissionSample), hint: messages.folderPermissionFnosHint },
    {
      name: "普通部署",
      response: () => jsonResponse(loadApiSample(permissionSample).status, without(sampleBody(permissionSample), ["error", "details", "deployment"])),
      hint: messages.folderPermissionHint("1000", "1000"),
    },
  ])("$name 在进入无权限目录时显示相应提示", async ({ response, hint }) => {
    const path = "/shares/Music Share";
    const requests = stubFetch(({ path: requestPath }) => {
      if (requestPath === foldersPath) {
        return jsonResponse(200, { ...startFolder, items: [{ name: path, path, selectable: true, registered: false }] });
      }
      return response();
    });
    renderBrowser();
    fireEvent.click(await screen.findByRole("button", { name: path }));
    expect(await screen.findByText(hint)).toBeTruthy();
    expect(screen.getByText(messages.folderPermissionDenied)).toBeTruthy();
    expect(requests.at(-1)?.path).toBe(`${foldersPath}?${new URLSearchParams({ path })}`);
  });
});
