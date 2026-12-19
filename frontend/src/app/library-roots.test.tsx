import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { decodeFolderListing, decodeRootList, decodeRootOperationList } from "../features/library/api/decoders";
import { sampleBody } from "../test/api-samples";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installLibraryApi, seedScan, type FakeLibrary } from "../test/fake-library";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
const rootsPath = "/api/v1/library-roots";
const rootPath = /^\/api\/v1\/library-roots\/[^/]+$/;
const restorePath = /^\/api\/v1\/library-roots\/[^/]+\/restore$/;
// 后端样本里 classical-a（启用，revision 1）与 classical-b（已停用，revision 2）的目录 ID。
const classicalA = "00000000-0000-4000-8000-000000000001";

function setup(options: { role?: "admin" | "user"; library?: Partial<FakeLibrary> } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: options.role === "user" ? "listener" : "curator" });
  installOverviewApi(api);
  const library = installLibraryApi(api, options.library);
  return { api, library };
}

const heading = (name: string) => screen.findByRole("heading", { level: 1, name });

const rootList = () => screen.getByRole("list", { name: "音乐目录列表" });
/** 音乐目录列表里有没有这个目录（只看目录名）。 */
const hasRoot = (name: string) => within(rootList()).queryByText(name, { exact: true }) !== null;

function rowOf(name: string): HTMLElement {
  const row = within(rootList()).getByText(name, { exact: true }).closest("li");
  if (row === null) throw new Error(`没有找到目录 ${name} 所在的行`);
  return row;
}

/** 目录行尾的“更多”菜单里选一项。 */
async function chooseRootAction(name: string, action: string) {
  await userEvent.click(within(rowOf(name)).getByRole("button", { name: `目录 ${name} 的更多操作` }));
  await userEvent.click(within(screen.getByRole("menu", { name: `目录 ${name} 的更多操作` })).getByRole("menuitem", { name: action }));
}

/** 目录行尾“更多”菜单里各项的名字（读完按 Esc 关上）。 */
async function rootActions(name: string): Promise<string[]> {
  await userEvent.click(within(rowOf(name)).getByRole("button", { name: `目录 ${name} 的更多操作` }));
  const names = within(screen.getByRole("menu", { name: `目录 ${name} 的更多操作` })).getAllByRole("menuitem").map((item) => item.textContent);
  await userEvent.keyboard("{Escape}");
  return names;
}

async function openLibrary(options: Parameters<typeof setup>[0] = {}) {
  const context = setup(options);
  const rendered = renderApp({ path: "/settings/library" });
  await heading("曲库");
  await waitFor(() => expect(hasRoot("classical-a")).toBe(true));
  return { ...context, ...rendered };
}

const addDialog = () => screen.getByRole("dialog", { name: "添加音乐目录" });

/** 音乐目录卡片标题行的“添加目录…”打开对话框（已经开着就用它）。 */
async function openAddDialog(): Promise<HTMLElement> {
  const open = screen.queryByRole("dialog", { name: "添加音乐目录" });
  if (open !== null) return open;
  await userEvent.click(screen.getByRole("button", { name: "添加目录…" }));
  return screen.findByRole("dialog", { name: "添加音乐目录" });
}

async function addRoot(path: string) {
  const dialog = await openAddDialog();
  await userEvent.type(within(dialog).getByLabelText("目录路径"), path);
  await userEvent.click(within(dialog).getByRole("button", { name: "添加目录" }));
}

/** 添加成功：对话框关闭；再打开时输入框是空的（关闭后不保留输入），然后取消。 */
async function expectAddDialogClosedAndCleared() {
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "添加音乐目录" })).toBeNull());
  const dialog = await openAddDialog();
  expect((within(dialog).getByLabelText("目录路径") as HTMLInputElement).value).toBe("");
  await userEvent.click(within(dialog).getByRole("button", { name: "取消" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "添加音乐目录" })).toBeNull());
}

describe("曲库：访问与目录列表", () => {
  it("目录与扫描标签页中目录在全库处理前，只有停用的目录有状态标签", async () => {
    await openLibrary();
    const sections = screen.getAllByRole("heading", { level: 2 }).map((node) => node.textContent);
    expect(sections.filter((name) => name !== null && ["全库处理", "扫描", "目录", "音乐目录", "扫描记录", "目录操作记录"].includes(name))).toEqual(["目录", "全库处理"]);
    expect(within(rowOf("classical-a")).queryByText("启用")).toBeNull();
    expect(within(rowOf("classical-a")).queryByText("已停用")).toBeNull();
    expect(await rootActions("classical-a")).toEqual(["不扫描的文件夹…", "改路径…", "停用目录"]);
    expect(within(rowOf("classical-b")).getByText("已停用")).toBeTruthy();
    // 只有已停用的目录能移除，排在最后。
    expect(await rootActions("classical-b")).toEqual(["不扫描的文件夹…", "改路径…", "恢复目录", "移除目录"]);
    // 不显示服务器路径。
    expect(rootList().textContent).not.toContain("/music");
    expect(document.title).toBe("曲库 · ROOMusic");
  });

  it("目录行显示服务器返回的曲目数", async () => {
    await openLibrary();
    expect(rowOf("classical-a").textContent).toContain("1 首");
    expect(rowOf("classical-b").textContent).toContain("0 首");
  });

  it.each([
    { modes: ["realtime", "realtime"], state: "实时监听" },
    { modes: ["scheduled", "scheduled"], state: "定时扫描" },
    { modes: ["realtime", "scheduled"], state: "1 个实时监听" },
  ] as const)("目录流程步骤说明 $state", async ({ modes, state }) => {
    const { library } = setup();
    library.roots = library.roots.map((root, index) => ({ ...root, status: "active", scan_watch_mode: modes[index] ?? null }));
    renderApp({ path: "/settings/library" });
    const flow = within(await screen.findByRole("list", { name: "曲库的处理流程" }));
    expect(await flow.findByRole("link", { name: `目录：2 个，${state}` })).toBeTruthy();
  });

  it("首次扫描前未知的监听方式不显示成定时扫描", async () => {
    const { library } = setup();
    library.roots = library.roots.map((root) => ({ ...root, scan_watch_mode: null }));
    renderApp({ path: "/settings/library" });
    const flow = within(await screen.findByRole("list", { name: "曲库的处理流程" }));
    const directory = await flow.findByRole("link", { name: /^目录：1 个/ });
    expect(directory.getAttribute("aria-label")).not.toContain("定时扫描");
  });

  it("设置分栏里管理员有“曲库”，当前页有 aria-current", async () => {
    await openLibrary();
    const nav = screen.getByRole("navigation", { name: "设置" });
    expect(within(nav).getByRole("link", { name: "曲库" }).getAttribute("aria-current")).toBe("page");
  });

  it("成员直接访问：显示“需要管理员权限”，不请求任何管理接口，导航里也没有这一项", async () => {
    const { api } = setup({ role: "user" });
    renderApp({ path: "/settings/library" });
    expect(await heading("需要管理员权限")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "曲库" })).toBeNull();
    for (const path of [rootsPath, "/api/v1/library-root-operations", "/api/v1/scans/active", "/api/v1/scans"]) {
      expect(api.requestsTo("GET", path)).toHaveLength(0);
    }
  });

  it("空列表时提示添加第一个目录", async () => {
    setup({ library: { roots: [], operations: [] } });
    renderApp({ path: "/settings/library" });
    expect(await screen.findByText(/还没有音乐目录/)).toBeTruthy();
    await openRootOperations();
    expect(await screen.findByText("还没有目录操作记录。")).toBeTruthy();
  });
});

describe("浏览文件夹", () => {
  it("进入子文件夹后自然排序，选择后填写路径并还焦点，提交添加", async () => {
    const { api } = await openLibrary();
    const child = decodeFolderListing(sampleBody("library-folders/child"));
    const musicQuery = new URLSearchParams({ path: "/music" });
    const childQuery = new URLSearchParams({ path: "/music/classical-a" });
    api.on("GET", `/api/v1/library-folders?${childQuery}`, () => jsonResponse(200, {
      ...child,
      items: [
        ...child.items,
        { name: "Disc 10", path: "/music/classical-a/Disc 10", registered: false, selectable: true },
        { name: "Disc 2", path: "/music/classical-a/Disc 2", registered: false, selectable: true },
      ],
    }));

    const dialog = await openAddDialog();
    expect(within(dialog).getByText("点击路径框选择文件夹，也可以直接输入路径。")).toBeTruthy();
    const input = within(dialog).getByRole("combobox", { name: "目录路径" });
    await userEvent.click(input);
    const browser = await screen.findByRole("dialog", { name: "选择文件夹" });
    expect(within(browser).queryByRole("button", { name: "选择 /" })).toBeNull();
    expect(await within(browser).findByRole("button", { name: "选择 music" })).toBeTruthy();
    await userEvent.click(within(browser).getByRole("button", { name: /^music$/ }));
    await within(browser).findByRole("button", { name: /^classical-a$/ });
    await userEvent.click(within(browser).getByRole("button", { name: /^classical-a$/ }));
    await within(browser).findByRole("button", { name: "album" });
    expect(within(browser).getAllByRole("button", { name: /^Disc / }).map((button) => button.textContent)).toEqual(["Disc 2", "Disc 10"]);
    await userEvent.click(within(browser).getByRole("button", { name: "选择 album" }));

    expect(screen.queryByRole("dialog", { name: "选择文件夹" })).toBeNull();
    expect((input as HTMLInputElement).value).toBe("/music/classical-a/album");
    expect(document.activeElement).toBe(input);
    expect(input.getAttribute("aria-expanded")).toBe("false");
    expect(api.requestsTo("GET", "/api/v1/library-folders").map((request) => request.path)).toEqual([
      "/api/v1/library-folders",
      `/api/v1/library-folders?${musicQuery}`,
      `/api/v1/library-folders?${childQuery}`,
    ]);

    await userEvent.click(within(addDialog()).getByRole("button", { name: "添加目录" }));
    expect(await screen.findByText(/已添加目录“album”/)).toBeTruthy();
    expect(hasRoot("album")).toBe(true);
    expect(api.requestsTo("POST", rootsPath)[0]?.body).toEqual({ path: "/music/classical-a/album" });
  });

  it("子文件夹打不开时显示错误，可以回到开头继续浏览", async () => {
    const { api } = await openLibrary();
    const musicQuery = new URLSearchParams({ path: "/music" });
    api.on("GET", `/api/v1/library-folders?${musicQuery}`, () => sampleResponse("errors/invalid-library-folder"));
    await userEvent.click(within(await openAddDialog()).getByRole("combobox", { name: "目录路径" }));
    const browser = await screen.findByRole("dialog", { name: "选择文件夹" });
    await userEvent.click(await within(browser).findByRole("button", { name: /^music$/ }));
    expect(await within(browser).findByText("无法打开此文件夹。")).toBeTruthy();
    await userEvent.click(within(browser).getByRole("button", { name: "回到开头" }));

    expect(await within(browser).findByRole("button", { name: /^music$/ })).toBeTruthy();
    expect(within(browser).getByText("/")).toBeTruthy();
    expect(within(browser).queryByText("无法打开此文件夹。")).toBeNull();
    expect(within(browser).queryByRole("button", { name: "回到开头" })).toBeNull();
    expect(api.requestsTo("POST", rootsPath)).toHaveLength(0);
  });

  it("没有读取权限时说明运行身份，可以回到开头", async () => {
    const { api } = await openLibrary();
    const musicQuery = new URLSearchParams({ path: "/music" });
    api.on("GET", `/api/v1/library-folders?${musicQuery}`, () => jsonResponse(400, {
      error: { code: "library_folder_permission_denied", message: "没有读取此文件夹的权限。", details: { uid: "1000", gid: "100" } },
      request_id: "sample-request",
    }));
    await userEvent.click(within(await openAddDialog()).getByRole("combobox", { name: "目录路径" }));
    const browser = await screen.findByRole("dialog", { name: "选择文件夹" });
    await userEvent.click(await within(browser).findByRole("button", { name: /^music$/ }));

    expect(await within(browser).findByText("没有读取此文件夹的权限。")).toBeTruthy();
    expect(within(browser).getByText("ROOMusic 以 UID 1000、GID 100 运行。请为它放开读取权限，或在 .env 中修改 PUID、PGID。")).toBeTruthy();
    expect(within(browser).queryByText("无法打开此文件夹。")).toBeNull();
    await userEvent.click(within(browser).getByRole("button", { name: "回到开头" }));
    expect(await within(browser).findByRole("button", { name: /^music$/ })).toBeTruthy();
  });

  it("以 root 运行仍没有读取权限时提示网络存储可能降权", async () => {
    const { api } = await openLibrary();
    const musicQuery = new URLSearchParams({ path: "/music" });
    api.on("GET", `/api/v1/library-folders?${musicQuery}`, () => jsonResponse(400, {
      error: { code: "library_folder_permission_denied", message: "没有读取此文件夹的权限。", details: { uid: "0", gid: "0" } },
      request_id: "sample-request",
    }));
    await userEvent.click(within(await openAddDialog()).getByRole("combobox", { name: "目录路径" }));
    const browser = await screen.findByRole("dialog", { name: "选择文件夹" });
    await userEvent.click(await within(browser).findByRole("button", { name: /^music$/ }));

    expect(await within(browser).findByText("没有读取此文件夹的权限。")).toBeTruthy();
    expect(within(browser).getByText("ROOMusic 以 root 运行仍读不了。音乐在网络存储上时 root 可能被降权（如开了 root_squash 的 NFS），请把 PUID、PGID 改为音乐目录的属主。")).toBeTruthy();
    expect(within(browser).queryByText(/ROOMusic 以 UID 0、/)).toBeNull();
  });
});

describe("新增目录", () => {
  it("成功：请求带幂等键，列表刷新，提示结果，输入清空", async () => {
    const { api } = await openLibrary();
    await addRoot("/music/new-album");

    expect(await screen.findByText(/已添加目录“new-album”/)).toBeTruthy();
    const toast = within(screen.getByRole("region", { name: "提示" }));
    expect(toast.getByRole("button", { name: "扫描改动" })).toBeTruthy();
    const [request] = api.requestsTo("POST", rootsPath);
    expect(request?.body).toEqual({ path: "/music/new-album" });
    expect(request?.headers.get("Idempotency-Key")).toMatch(uuidPattern);
    expect(request?.headers.get("Content-Type")).toBe("application/json");
    expect(hasRoot("new-album")).toBe(true);
    await expectAddDialogClosedAndCleared();
  });

  it.each([
    { deployment: "docker", error: "容器里没有这个路径。容器内的路径与主机上的不同，音乐目录默认挂载在 /music，可以点路径框选择。" },
    { deployment: "fnos", error: "此路径不在 ROOMusic 可访问的文件夹里。请在飞牛应用中心打开 ROOMusic 的“应用设置 → 可访问文件”，添加这个文件夹或它的上级文件夹。" },
  ])("$deployment 路径被后端拒绝：错误显示在输入框旁并保留输入，修改后错误消失", async ({ deployment, error }) => {
    const { api } = await openLibrary();
    api.on("GET", "/api/v1/library-folders", () => jsonResponse(200, {
      path: "/", parent: null, can_go_up: false, registered: false, selectable: false, truncated: false, deployment, empty: false, items: [],
    }));
    await addRoot("/elsewhere/album");

    const dialog = within(addDialog());
    const input = dialog.getByLabelText("目录路径") as HTMLInputElement;
    expect(await dialog.findByText(error)).toBeTruthy();
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(input.value).toBe("/elsewhere/album");
    expect(screen.queryByRole("alert")).toBeNull();

    await userEvent.type(input, "x");
    expect(dialog.queryByText(error)).toBeNull();
  });

  it("没有填写路径：不发请求，提示填写", async () => {
    const { api } = await openLibrary();
    await userEvent.click(within(await openAddDialog()).getByRole("button", { name: "添加目录" }));
    expect(await screen.findByText("请输入目录的绝对路径。")).toBeTruthy();
    expect(api.requestsTo("POST", rootsPath)).toHaveLength(0);
  });

  it("路径已登记且停用：说明已登记但没有自动恢复，列表不变", async () => {
    await openLibrary();
    await addRoot("/music/classical-b");
    expect(await screen.findByText(/已添加，目前处于停用状态/)).toBeTruthy();
    expect(within(rowOf("classical-b")).getByText("已停用")).toBeTruthy();
  });

  it("路径已登记且启用：提示已经添加过", async () => {
    await openLibrary();
    await addRoot("/music/classical-a");
    expect(await screen.findByText(/目录“[^”]+”已添加。/)).toBeTruthy();
  });

  it("响应丢失（服务端已执行）：提示结果未确认，列表已显示新目录，重试沿用同一个幂等键且不重复创建", async () => {
    const { api, library } = await openLibrary({ library: { loseResponses: 1 } });
    await addRoot("/music/lost-response");

    // 结果不确定的提示留在对话框里，输入保留。
    const alert = await within(addDialog()).findByRole("alert");
    expect(within(alert).getByText("无法确认结果")).toBeTruthy();
    expect(within(alert).getByText(/无法确认操作是否完成/)).toBeTruthy();
    await waitFor(() => expect(hasRoot("lost-response")).toBe(true));
    expect((within(addDialog()).getByLabelText("目录路径") as HTMLInputElement).value).toBe("/music/lost-response");

    const operationsBefore = library.operations.length;
    await userEvent.click(within(alert).getByRole("button", { name: "重试" }));
    expect(await screen.findByText(/目录“[^”]+”已添加。/)).toBeTruthy();

    const [first, second] = api.requestsTo("POST", rootsPath);
    expect(second?.headers.get("Idempotency-Key")).toBe(first?.headers.get("Idempotency-Key"));
    expect(second?.body).toEqual(first?.body);
    expect(library.operations).toHaveLength(operationsBefore);
    expect(library.roots.filter((root) => root.name === "lost-response")).toHaveLength(1);
    // 重试成功后和首次提交成功一样关闭对话框、清空输入。
    await expectAddDialogClosedAndCleared();
  });

  it("失败后用户改了输入再点“重试”：重试的是原来的路径，成功后不清掉用户新输入的内容", async () => {
    const { api } = await openLibrary({ library: { loseResponses: 1 } });
    await addRoot("/music/first-try");
    const alert = await within(addDialog()).findByRole("alert");
    const input = within(addDialog()).getByLabelText("目录路径") as HTMLInputElement;
    await userEvent.clear(input);
    await userEvent.type(input, "/music/other");

    await userEvent.click(within(alert).getByRole("button", { name: "重试" }));
    await screen.findByText(/目录“[^”]+”已添加。/);
    expect(api.requestsTo("POST", rootsPath).at(-1)?.body).toEqual({ path: "/music/first-try" });
    expect(input.value).toBe("/music/other");
  });

  it("不同路径的两次新增是两个意图，幂等键不同", async () => {
    const { api } = await openLibrary();
    await addRoot("/music/first");
    await screen.findByText(/已添加目录“first”/);
    await addRoot("/music/second");
    await screen.findByText(/已添加目录“second”/);
    const keys = api.requestsTo("POST", rootsPath).map((request) => request.headers.get("Idempotency-Key"));
    expect(keys).toHaveLength(2);
    expect(new Set(keys).size).toBe(2);
  });
});

describe("停用目录", () => {
  async function openDisableDialog(name = "classical-a") {
    await chooseRootAction(name, "停用目录");
    return screen.findByRole("dialog", { name: `停用目录“${name}”？` });
  }

  it("停用前要确认：对话框说明影响范围，初始焦点在取消上；取消不发请求", async () => {
    const { api } = await openLibrary();
    const dialog = await openDisableDialog();
    expect(within(dialog).getByText("停用后，扫描将跳过此目录，其中的曲目也无法播放。恢复后即可再次播放。")).toBeTruthy();
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "取消" }));

    await userEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.requestsTo("PATCH", rootPath)).toHaveLength(0);
  });

  it("确认后带着界面上看到的 revision 与幂等键发出请求，成功后关闭对话框并刷新列表", async () => {
    const { api, library } = await openLibrary();
    const dialog = await openDisableDialog();
    await userEvent.click(within(dialog).getByRole("button", { name: "停用目录" }));

    expect(await screen.findByText(/已停用目录“classical-a”/)).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    const [request] = api.requestsTo("PATCH", rootPath);
    expect(request?.body).toEqual({ status: "disabled", expected_revision: 1 });
    expect(request?.headers.get("Idempotency-Key")).toMatch(uuidPattern);
    expect(within(rowOf("classical-a")).getByText("已停用")).toBeTruthy();
    expect(await rootActions("classical-a")).toContain("恢复目录");
    expect(library.operations[0]).toMatchObject({ operation: "disable", status: "succeeded", revision: 2 });
  });

  it("提交中按钮忙碌，重复点击不会再发请求", async () => {
    const { api } = await openLibrary();
    const gate = deferred<Response>();
    api.on("PATCH", `${rootsPath}/${classicalA}`, () => gate.promise);

    const dialog = await openDisableDialog();
    const confirm = within(dialog).getByRole("button", { name: "停用目录" });
    await userEvent.click(confirm);
    await waitFor(() => expect(confirm.getAttribute("aria-busy")).toBe("true"));
    await userEvent.click(confirm);
    expect(api.requestsTo("PATCH", `${rootsPath}/${classicalA}`)).toHaveLength(1);

    gate.resolve(jsonResponse(200, { id: classicalA, path: "classical-a", status: "disabled", revision: 2 }));
    expect(await screen.findByText(/已停用目录“classical-a”/)).toBeTruthy();
  });

  it("409 revision_conflict：目录在此期间变了，对话框关闭，列表已刷新并说明原因", async () => {
    const { api, library } = await openLibrary();
    const dialog = await openDisableDialog();
    const listsBefore = api.requestsTo("GET", rootsPath).length;
    // 另一位管理员在此期间操作了这个目录。
    const [first] = library.roots;
    if (first === undefined) throw new Error("没有种子目录");
    library.roots[0] = { ...first, revision: 5 };

    await userEvent.click(within(dialog).getByRole("button", { name: "停用目录" }));
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText(/目录已发生变化，列表已刷新/)).toBeTruthy();
    expect(within(alert).getByText("无法完成操作")).toBeTruthy();
    expect(within(alert).queryByRole("button", { name: "重试" })).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.requestsTo("GET", rootsPath).length).toBeGreaterThan(listsBefore);
    // 再次停用要用新的 revision：这是新的意图。
    await userEvent.click(within(alert).getByRole("button", { name: "关闭提示" }));
    await chooseRootAction("classical-a", "停用目录");
    await userEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "停用目录" }));
    expect(await screen.findByText(/已停用目录“classical-a”/)).toBeTruthy();
    expect(api.requestsTo("PATCH", rootPath).at(-1)?.body).toEqual({ status: "disabled", expected_revision: 5 });
  });

  it("404 not_found：目录已不存在，提示并刷新", async () => {
    const { api } = await openLibrary();
    api.on("PATCH", `${rootsPath}/${classicalA}`, () =>
      jsonResponse(404, { error: { code: "not_found", message: "目录不存在。" }, request_id: "sample-request" }),
    );
    await userEvent.click(within(await openDisableDialog()).getByRole("button", { name: "停用目录" }));
    expect(await screen.findByText("目录已不存在，列表已刷新。")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("409 idempotency_conflict：显示错误并要求重新操作，没有重试按钮", async () => {
    const { api } = await openLibrary();
    api.on("PATCH", `${rootsPath}/${classicalA}`, () => sampleResponse("errors/idempotency-conflict"));
    await userEvent.click(within(await openDisableDialog()).getByRole("button", { name: "停用目录" }));
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("操作冲突，请重试。")).toBeTruthy();
    expect(within(alert).queryByRole("button", { name: "重试" })).toBeNull();
  });

  it("响应丢失（服务端已执行）：对话框保持打开并显示结果未确认，列表已是新状态；重试沿用同一个键，不重复执行", async () => {
    const { api, library } = await openLibrary({ library: { loseResponses: 1 } });
    const dialog = await openDisableDialog();
    await userEvent.click(within(dialog).getByRole("button", { name: "停用目录" }));

    expect(await within(dialog).findByText("无法确认结果")).toBeTruthy();
    expect(within(dialog).getByText(/无法确认操作是否完成/)).toBeTruthy();
    expect(await within(rowOf("classical-a")).findByText("已停用")).toBeTruthy();
    const operationsBefore = library.operations.length;

    await userEvent.click(within(dialog).getByRole("button", { name: "重试停用" }));
    expect(await screen.findByText(/已停用目录“classical-a”/)).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();

    const [first, second] = api.requestsTo("PATCH", rootPath);
    expect(second?.headers.get("Idempotency-Key")).toBe(first?.headers.get("Idempotency-Key"));
    expect(second?.body).toEqual(first?.body);
    expect(library.operations).toHaveLength(operationsBefore);
  });

  it("请求丢失（服务端没有执行）：同样可以用同一个键重试，重试后真正执行", async () => {
    const { api, library } = await openLibrary({ library: { loseRequests: 1 } });
    const dialog = await openDisableDialog();
    await userEvent.click(within(dialog).getByRole("button", { name: "停用目录" }));
    expect(await within(dialog).findByText("无法确认结果")).toBeTruthy();
    expect(within(rowOf("classical-a")).queryByText("已停用")).toBeNull();

    await userEvent.click(within(dialog).getByRole("button", { name: "重试停用" }));
    expect(await screen.findByText(/已停用目录“classical-a”/)).toBeTruthy();
    const [first, second] = api.requestsTo("PATCH", rootPath);
    expect(second?.headers.get("Idempotency-Key")).toBe(first?.headers.get("Idempotency-Key"));
    expect(library.roots[0]?.status).toBe("disabled");
  });

  it("结果未确认时取消：对话框关闭，页面上不残留错误", async () => {
    await openLibrary({ library: { loseResponses: 1 } });
    const dialog = await openDisableDialog();
    await userEvent.click(within(dialog).getByRole("button", { name: "停用目录" }));
    await within(dialog).findByText("无法确认结果");

    await userEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("会话在操作中失效（401）：回到登录页", async () => {
    const { api } = await openLibrary();
    api.on("PATCH", `${rootsPath}/${classicalA}`, () => sampleResponse("errors/unauthorized"));
    await userEvent.click(within(await openDisableDialog()).getByRole("button", { name: "停用目录" }));
    expect(await heading("登录")).toBeTruthy();
    expect(screen.queryByRole("list", { name: "音乐目录列表" })).toBeNull();
  });
});

describe("恢复目录", () => {
  it("恢复直接执行，不需要确认：带 revision 与幂等键，成功后列表里不再标“已停用”", async () => {
    const { api } = await openLibrary();
    await chooseRootAction("classical-b", "恢复目录");

    expect(await screen.findByText(/已恢复目录“classical-b”/)).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    const [request] = api.requestsTo("POST", restorePath);
    expect(request?.body).toEqual({ expected_revision: 2 });
    expect(request?.headers.get("Idempotency-Key")).toMatch(uuidPattern);
    await waitFor(() => expect(within(rowOf("classical-b")).queryByText("已停用")).toBeNull());
  });

  it("恢复遇到 409：提示目录已变化，不假装成功", async () => {
    const { library } = await openLibrary();
    const second = library.roots[1];
    if (second === undefined) throw new Error("没有种子目录");
    library.roots[1] = { ...second, revision: 9 };
    await chooseRootAction("classical-b", "恢复目录");
    expect(await screen.findByText(/目录已发生变化，列表已刷新/)).toBeTruthy();
    expect(within(rowOf("classical-b")).getByText("已停用")).toBeTruthy();
  });

  it("恢复后的下一次停用与恢复是不同的意图，幂等键不同", async () => {
    const { api } = await openLibrary();
    await chooseRootAction("classical-b", "恢复目录");
    await screen.findByText(/已恢复目录“classical-b”/);
    await chooseRootAction("classical-b", "停用目录");
    await userEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "停用目录" }));
    await screen.findByText(/已停用目录“classical-b”/);

    const restoreKey = api.requestsTo("POST", restorePath)[0]?.headers.get("Idempotency-Key");
    const disableKey = api.requestsTo("PATCH", rootPath)[0]?.headers.get("Idempotency-Key");
    expect(restoreKey).toMatch(uuidPattern);
    expect(disableKey).toMatch(uuidPattern);
    expect(restoreKey).not.toBe(disableKey);
    // 停用请求带的是恢复之后的新 revision。
    expect(api.requestsTo("PATCH", rootPath)[0]?.body).toEqual({ status: "disabled", expected_revision: 3 });
  });
});

describe("移除目录", () => {
  // 样本里 classical-b 已停用、没有曲目；需要曲目数时改种子数据。
  const classicalB = "00000000-0000-4000-8000-000000000002";

  async function openRemoveDialog(name = "classical-b") {
    await chooseRootAction(name, "移除目录");
    return screen.findByRole("dialog", { name: `移除目录“${name}”？` });
  }

  /** 样本目录，classical-b 改成有这么多已入库曲目。 */
  function rootsWithTracks(count: number) {
    return decodeRootList(sampleBody("library-roots/list")).items.map((root) => (root.id === classicalB ? { ...root, track_count: count } : root));
  }

  it("确认框写明要删除的曲目数、收藏歌单里的曲目也会删、磁盘文件保留与不能撤销；初始焦点在取消上，取消不发请求", async () => {
    const { api } = await openLibrary({ library: { roots: rootsWithTracks(1234) } });
    expect(within(rowOf("classical-b")).getByText("1,234 首")).toBeTruthy();
    const dialog = await openRemoveDialog();

    expect(within(dialog).getByText("1,234").closest("p")?.textContent?.replace(/\s+/g, "")).toBe("1,234首曲目将从曲库删除，所在的专辑也一并删除");
    expect(within(dialog).getByText("收藏、评分、歌单和播放记录中的这些曲目也会删除")).toBeTruthy();
    expect(within(dialog).getByText("磁盘上的文件不会删除")).toBeTruthy();
    expect(within(dialog).getByText("移除后无法撤销。以后重新添加此目录，其中的曲目会作为新曲目重新扫描。")).toBeTruthy();
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "取消" }));

    await userEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.requestsTo("DELETE", rootPath)).toHaveLength(0);
  });

  it("没有已入库曲目的目录：不写曲目数、收藏歌单那一行与不能撤销的警示", async () => {
    await openLibrary();
    const dialog = await openRemoveDialog();
    expect(within(dialog).getByText("此目录中没有已入库的曲目。")).toBeTruthy();
    expect(within(dialog).queryByText(/收藏、评分、歌单/)).toBeNull();
    expect(within(dialog).queryByText(/无法撤销/)).toBeNull();
    expect(within(dialog).getByText("磁盘上的文件不会删除")).toBeTruthy();
  });

  it("确认后带 revision 与幂等键发出 DELETE，成功后对话框关闭、目录从列表消失，操作记录里仍能看到这个目录的名字", async () => {
    const { api, library } = await openLibrary();
    const dialog = await openRemoveDialog();
    await userEvent.click(within(dialog).getByRole("button", { name: "移除目录" }));

    expect(await screen.findByText(/已移除目录“classical-b”/)).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    const [request] = api.requestsTo("DELETE", rootPath);
    expect(request?.path).toBe(`${rootsPath}/${classicalB}`);
    expect(request?.body).toEqual({ expected_revision: 2 });
    expect(request?.headers.get("Idempotency-Key")).toMatch(uuidPattern);
    await waitFor(() => expect(hasRoot("classical-b")).toBe(false));
    expect(hasRoot("classical-a")).toBe(true);

    await openRootOperations();
    const table = await screen.findByRole("table", { name: "目录操作记录" });
    await waitFor(() => expect(within(within(table).getAllByRole("row")[1] as HTMLElement).getAllByRole("cell")[2]?.textContent).toBe("移除"));
    const first = within(within(table).getAllByRole("row")[1] as HTMLElement).getAllByRole("cell");
    expect(first[1]?.textContent).toBe("classical-b");
    // 这个目录此前的记录也还显示名字，不变成占位。
    const bRows = within(table).getAllByRole("row").slice(1).filter((row) => within(row).queryByText("classical-b") !== null);
    expect(bRows.length).toBeGreaterThan(1);
    expect(library.operations[0]).toMatchObject({ operation: "remove", status: "succeeded", root_name: "classical-b" });
  });

  it("正在扫描（409 scan_running）：对话框关闭，提示等扫描结束，目录仍在", async () => {
    const { api } = await openLibrary();
    api.on("DELETE", `${rootsPath}/${classicalB}`, () => sampleResponse("errors/scan-running"));
    await userEvent.click(within(await openRemoveDialog()).getByRole("button", { name: "移除目录" }));

    expect(await screen.findByText("正在扫描，请等扫描结束后再移除。")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(hasRoot("classical-b")).toBe(true);
  });

  it("409 revision_conflict：目录在此期间变了，对话框关闭并说明原因", async () => {
    const { library } = await openLibrary();
    const dialog = await openRemoveDialog();
    const second = library.roots[1];
    if (second === undefined) throw new Error("没有种子目录");
    library.roots[1] = { ...second, revision: 9 };
    await userEvent.click(within(dialog).getByRole("button", { name: "移除目录" }));

    expect(await screen.findByText(/目录已发生变化，列表已刷新/)).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(hasRoot("classical-b")).toBe(true);
  });

  it("响应丢失（服务端已执行）：对话框保持打开并显示结果未确认；重试沿用同一个键，回放第一次的结果", async () => {
    const { api, library } = await openLibrary({ library: { loseResponses: 1 } });
    const dialog = await openRemoveDialog();
    await userEvent.click(within(dialog).getByRole("button", { name: "移除目录" }));

    expect(await within(dialog).findByText("无法确认结果")).toBeTruthy();
    await waitFor(() => expect(hasRoot("classical-b")).toBe(false));
    const operationsBefore = library.operations.length;

    await userEvent.click(within(dialog).getByRole("button", { name: "重试移除" }));
    expect(await screen.findByText(/已移除目录“classical-b”/)).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    const [first, second] = api.requestsTo("DELETE", rootPath);
    expect(second?.headers.get("Idempotency-Key")).toBe(first?.headers.get("Idempotency-Key"));
    expect(second?.body).toEqual(first?.body);
    expect(library.operations).toHaveLength(operationsBefore);
  });
});

describe("修改目录路径", () => {
  const relocatePath = `${rootsPath}/${classicalA}/relocate`;
  const selectedPath = "/music/classical-a/album";

  async function selectNewLocation(name = "classical-a") {
    await chooseRootAction(name, "改路径…");
    const dialog = await screen.findByRole("dialog", { name: `修改“${name}”的路径` });
    const browser = within(dialog).getByRole("group", { name: "选择文件夹" });
    await userEvent.click(await within(browser).findByRole("button", { name: /^music$/ }));
    await userEvent.click(await within(browser).findByRole("button", { name: /^classical-a$/ }));
    await userEvent.click(await within(browser).findByRole("button", { name: "选择 album" }));
    expect(within(dialog).getByText(selectedPath)).toBeTruthy();
    return dialog;
  }

  // 页面替身只模拟成功后的目录状态；真实响应与端点 decoder 的兼容性由 API 样本测试验证。
  function relocatedResponse(library: FakeLibrary): Response {
    const root = library.roots[0];
    if (root === undefined) throw new Error("没有种子目录");
    const updated = { ...root, name: "album", path: "album", revision: root.revision + 1 };
    library.roots[0] = updated;
    return jsonResponse(200, {
      id: updated.id, name: updated.name, path: updated.path, status: updated.status,
      revision: updated.revision, excluded_paths: updated.excluded_paths,
    });
  }

  it("确认改路径成功后才自动 POST 扫描，202 时关闭对话框并在曲库显示活动扫描", async () => {
    const { api, library, history } = await openLibrary();
    const pending = deferred<Response>();
    api.on("POST", relocatePath, () => pending.promise);
    const dialog = await selectNewLocation();
    await userEvent.click(within(dialog).getByRole("button", { name: "确定" }));

    await waitFor(() => expect(api.requestsTo("POST", relocatePath)).toHaveLength(1));
    const [request] = api.requestsTo("POST", relocatePath);
    expect(request?.body).toEqual({ path: selectedPath, expected_revision: 1 });
    expect(request?.headers.get("Idempotency-Key")).toMatch(uuidPattern);
    expect(api.requestsTo("POST", "/api/v1/scans")).toHaveLength(0);

    pending.resolve(relocatedResponse(library));
    const scan = within(await screen.findByRole("list", { name: "全库处理" }));
    const detail = await scan.findByRole("link", { name: "正在准备" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(history.location.href).toBe("/settings/library");
    expect(detail.getAttribute("href")).toBe(`/settings/library/scans/${library.activeScanId}`);
    const [scanRequest] = api.requestsTo("POST", "/api/v1/scans");
    expect(api.requestsTo("POST", "/api/v1/scans")).toHaveLength(1);
    expect(scanRequest?.body).toBeUndefined();
    expect(library.roots[0]).toMatchObject({ id: classicalA, name: "album", revision: 2 });
  });

  it("改路径后的扫描返回 200：留在本页提示已有扫描，目录列表已刷新", async () => {
    const { api, library, history } = await openLibrary();
    api.on("POST", relocatePath, () => {
      const response = relocatedResponse(library);
      // 改路径提交后、前端开始扫描前，另一个请求已经启动了扫描。
      seedScan(library, {}, true);
      return response;
    });
    const dialog = await selectNewLocation();
    await userEvent.click(within(dialog).getByRole("button", { name: "确定" }));

    expect(await screen.findByText(/已有扫描正在运行。/)).toBeTruthy();
    expect(history.location.pathname).toBe("/settings/library");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(hasRoot("album")).toBe(true);
    expect(screen.getByRole("link", { name: "查看此扫描" }).getAttribute("href")).toBe(`/settings/library/scans/${library.activeScanId}`);
    expect(api.requestsTo("POST", "/api/v1/scans")).toHaveLength(1);
    expect(library.scans.size).toBe(1);
  });

  it.each([
    ["scan_running", "正在扫描，请稍后重试。"],
    ["path_already_registered", "此文件夹已添加。"],
    ["revision_conflict", "目录已被修改，请重试。"],
  ])("%s 显示对应文案，保留所选路径且不发起扫描", async (code, message) => {
    const { api } = await openLibrary();
    api.on("POST", relocatePath, () => jsonResponse(409, {
      error: { code, message: "由错误码选择文案，不展示这段后端消息" }, request_id: "sample-request",
    }));
    const dialog = await selectNewLocation();
    await userEvent.click(within(dialog).getByRole("button", { name: "确定" }));

    const alert = await within(dialog).findByRole("alert");
    expect(within(alert).getByText(message)).toBeTruthy();
    expect(within(alert).queryByText("由错误码选择文案，不展示这段后端消息")).toBeNull();
    expect(within(dialog).getByText(selectedPath)).toBeTruthy();
    expect(api.requestsTo("POST", "/api/v1/scans")).toHaveLength(0);
    expect(hasRoot("classical-a")).toBe(true);
  });
});

async function openRootOperations() {
  await userEvent.click(within(await screen.findByRole("navigation", { name: "曲库" })).getByRole("link", { name: "记录" }));
  await userEvent.click(within(await screen.findByRole("navigation", { name: "记录" })).getByRole("link", { name: "目录操作" }));
}

describe("目录操作记录", () => {
  it("显示时间、目录、操作与结果（不显示内部版本号），失败的说明原因而不显示错误码；已移除的目录用记录里的名字，没有名字也对应不上的显示占位", async () => {
    await openLibrary();
    await openRootOperations();
    const table = await screen.findByRole("table", { name: "目录操作记录" });
    expect(within(table).getAllByRole("columnheader").map((header) => header.textContent)).toEqual(["时间", "目录", "操作", "结果"]);
    expect(within(table).queryByText(/Revision|错误码|operation_failed/)).toBeNull();
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(9);
    const cells = (index: number) => within(rows[index] as HTMLElement).getAllByRole("cell").map((cell) => cell.textContent?.replace(/\s+/g, ""));

    // 样本：最新三条是已移除目录 removed-library 的移除、停用与新增，目录 ID 已置空，名字取自记录。
    expect(cells(0)).toEqual([expect.any(String), "removed-library", "移除", "成功"]);
    expect(cells(2)).toEqual([expect.any(String), "removed-library", "新增", "成功"]);
    // 样本：失败的停用没有保存目录名，目录 ID 也不在当前列表里。
    expect(cells(3)).toEqual([expect.any(String), "—", "停用", "失败操作未完成，目录保持不变。"]);
    expect(cells(4)).toEqual([expect.any(String), "classical-b", "恢复", "成功"]);
  });

  it("没有列出的错误码与没有错误码的失败都写“操作没有完成”", async () => {
    const sample = decodeRootOperationList(sampleBody("library-root-operations/list")).items.find((item) => item.status === "failed");
    if (sample === undefined) throw new Error("目录操作记录样本里没有失败的记录");
    const { error_code: _code, ...withoutCode } = sample;
    await openLibrary({
      library: {
        operations: [
          { ...sample, id: "00000000-0000-4000-8000-0000000000f1", error_code: "some_new_code" },
          { ...withoutCode, id: "00000000-0000-4000-8000-0000000000f2" },
        ],
      },
    });
    await openRootOperations();
    const table = await screen.findByRole("table", { name: "目录操作记录" });
    const rows = within(table).getAllByRole("row").slice(1);
    for (const row of rows) expect(within(row).getAllByRole("cell")[3]?.textContent?.replace(/\s+/g, "")).toBe("失败操作未完成。");
    expect(within(table).queryByText(/some_new_code/)).toBeNull();
  });

  it("新的操作完成后记录刷新，最新的在最前", async () => {
    await openLibrary();
    await chooseRootAction("classical-b", "恢复目录");
    await screen.findByText(/已恢复目录“classical-b”/);
    await openRootOperations();
    const table = await screen.findByRole("table", { name: "目录操作记录" });
    await waitFor(() => expect(within(table).getAllByRole("row")).toHaveLength(11));
    const first = within(within(table).getAllByRole("row")[1] as HTMLElement).getAllByRole("cell");
    // 新记录只有目录 ID，名字按当前目录列表对应。
    expect(first[1]?.textContent).toBe("classical-b");
    expect(first[2]?.textContent).toBe("恢复");
    expect(first[3]?.textContent).toContain("成功");
  });
});
