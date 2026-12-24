import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { setDockOpen } from "../features/steward";
import { sampleBody } from "../test/api-samples";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installStewardApi, settingsOf, type StewardFake } from "../test/fake-steward";
import { jsonResponse, sampleResponse } from "../test/http";
import { withValue } from "../test/mutate";
import { renderApp } from "../test/render-app";

const settingsPath = "/api/v1/me/steward/settings";
const probePath = "/api/v1/me/steward/settings/probe";
const searchTestPath = "/api/v1/me/steward/settings/search-test";

/** 没有配置过的设置（样本 settings-empty）。 */
const emptySettings = () => settingsOf({ endpoint: "", key_last_four: "", key_saved: false, model: "", protocol: "", probe_result: null, probed_at: null, display_name: "", updated_at: null });
/** 检测到两个模型的设置。 */
const twoModels = (overrides: Record<string, unknown> = {}) =>
  settingsOf({ probe_result: { models: [{ id: "synthetic-model" }, { id: "bigger-model", display_name: "Bigger" }], protocol: "openai", tool_support: "supported" }, ...overrides });

function setup(options: { role?: "admin" | "user" } & Partial<StewardFake> = {}) {
  const { role = "admin", ...steward } = options;
  const api = installFakeApi();
  installFakeSession(api, { current: role === "admin" ? "curator" : "listener" });
  installOverviewApi(api);
  api.on("GET", "/api/v1/me/steward/tokens", () => sampleResponse("steward/tokens/list"));
  const state = installStewardApi(api, steward);
  const puts = () => api.requestsTo("PUT", settingsPath).map((request) => request.body);
  const probes = () => api.requestsTo("POST", probePath).map((request) => request.body);
  return { api, state, puts, probes };
}

async function openAgent(options: Parameters<typeof setup>[0] & { tab?: "chat" | "access" } = {}) {
  const { tab, ...rest } = options;
  const context = setup(rest);
  const view = renderApp({ path: tab === undefined ? "/settings/agent" : `/settings/agent?tab=${tab}` });
  await screen.findByRole("heading", { level: 1, name: "Agent" });
  return { ...context, ...view };
}

const group = (name: string) => within(screen.getByRole("region", { name }));
const findGroup = async (name: string) => within(await screen.findByRole("region", { name }));
const toasts = () => within(screen.getByRole("region", { name: "提示" }));
const headings = () => screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent);

/** 挂起检测请求，release 后按 respond 返回。 */
function holdProbe(api: ReturnType<typeof setup>["api"], respond: () => Response | Promise<Response>) {
  let release: () => void = () => undefined;
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  api.on("POST", probePath, async () => {
    await held;
    return respond();
  });
  return () => release();
}

afterEach(() => setDockOpen(false));

describe("设置 › Agent › 标签页", () => {
  it("默认是模型页，地址不带 tab；对话与访问写进地址，点“模型”回到不带 tab 的地址", async () => {
    const { history } = await openAgent();
    const tabs = within(screen.getByRole("navigation", { name: "Agent" }));
    expect(tabs.getAllByRole("link").map((link) => link.textContent)).toEqual(["模型", "对话", "MCP与访问"]);
    expect(tabs.getByRole("link", { name: "模型" }).getAttribute("aria-current")).toBe("page");
    await screen.findByRole("region", { name: "连接" });
    expect(headings()).toEqual(["连接", "模型用途", "联网搜索"]);

    await userEvent.click(tabs.getByRole("link", { name: "对话" }));
    await waitFor(() => expect(history.location.search).toBe("?tab=chat"));
    expect(await screen.findByRole("textbox", { name: "助手名称" })).toBeTruthy();
    expect(tabs.getByRole("link", { name: "对话" }).getAttribute("aria-current")).toBe("page");
    expect(headings()).toEqual(["新对话的默认模式", "记忆"]);

    await userEvent.click(tabs.getByRole("link", { name: "MCP与访问" }));
    await waitFor(() => expect(history.location.search).toBe("?tab=access"));
    expect(await screen.findByRole("heading", { level: 2, name: "访问令牌" })).toBeTruthy();
    expect(await screen.findByRole("heading", { level: 2, name: "成员" })).toBeTruthy();
    expect(headings()).toEqual(["访问令牌", "成员"]);

    await userEvent.click(tabs.getByRole("link", { name: "模型" }));
    await waitFor(() => expect(history.location.search).toBe(""));
    expect(await screen.findByRole("region", { name: "连接" })).toBeTruthy();
  });

  it("地址里不认识的 tab 落在模型页", async () => {
    await openAgent({ tab: "bogus" as "chat" });
    expect(await screen.findByRole("region", { name: "连接" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "模型" }).getAttribute("aria-current")).toBe("page");
  });

  it("面板里的“前往设置”落在模型页", async () => {
    setup({ settings: emptySettings() });
    const { history } = renderApp({ path: "/" });
    await screen.findByRole("heading", { level: 1, name: "概览" });
    await userEvent.click(await screen.findByRole("button", { name: "管家" }));
    await userEvent.click(within(await screen.findByRole("complementary", { name: "管家" })).getByRole("link", { name: "前往设置" }));
    await waitFor(() => expect(history.location.pathname).toBe("/settings/agent"));
    expect(history.location.search).toBe("");
    expect(await screen.findByRole("region", { name: "设置模型" })).toBeTruthy();
  });

  it("成员的三个标签页都没有自动整理与成员部分，也不请求管理员接口", async () => {
    const { api } = await openAgent({ role: "user" });
    const uses = await findGroup("模型用途");
    expect(uses.getByRole("button", { name: /^对话模型：/ })).toBeTruthy();
    expect(uses.queryByText("自动整理")).toBeNull();
    expect(uses.queryByRole("button", { name: "整理限额" })).toBeNull();

    await userEvent.click(screen.getByRole("link", { name: "MCP与访问" }));
    expect(await screen.findByRole("heading", { level: 2, name: "访问令牌" })).toBeTruthy();
    expect(screen.queryByRole("heading", { level: 2, name: "成员" })).toBeNull();
    await userEvent.click(screen.getByRole("link", { name: "对话" }));
    expect(await screen.findByRole("textbox", { name: "助手名称" })).toBeTruthy();
    for (const path of ["/api/v1/admin/curation/settings", "/api/v1/admin/steward/settings", "/api/v1/admin/steward/egress-allowlist"]) expect(api.requestsTo("GET", path)).toHaveLength(0);
  });

  it("成员开关关闭时：模型页只有说明，对话页只有只读的记忆，访问页仍有令牌", async () => {
    await openAgent({ role: "user", disabled: true });
    expect(await screen.findByText("管理员已暂时停用此功能")).toBeTruthy();
    expect(screen.getByText(/成员目前无法使用管家，名称和模型设置也暂时不可用/)).toBeTruthy();
    expect(screen.queryByLabelText("接口地址")).toBeNull();
    expect(screen.queryByRole("region", { name: "模型用途" })).toBeNull();

    await userEvent.click(screen.getByRole("link", { name: "对话" }));
    const memories = await findGroup("记忆");
    expect(await memories.findByText(/记忆只能查看和删除/)).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "助手名称" })).toBeNull();
    expect(screen.queryByRole("region", { name: "新对话的默认模式" })).toBeNull();
    expect(screen.queryByText("管理员已暂时停用此功能")).toBeNull();

    await userEvent.click(screen.getByRole("link", { name: "MCP与访问" }));
    expect(await screen.findByRole("heading", { level: 2, name: "访问令牌" })).toBeTruthy();
    expect(screen.queryByText("管理员已暂时停用此功能")).toBeNull();
  });
});

describe("设置 › Agent › 首次配置", () => {
  it("第一步提交地址、密钥与空模型，第二步只提交模型，之后可以对话；全程两次检测，密钥不留在页面、浏览器存储与 mutation 缓存里", async () => {
    const { history, runtime, puts, probes } = await openAgent({ settings: emptySettings() });
    const setupCard = await findGroup("设置模型");
    expect(setupCard.getByRole("heading", { level: 3, name: "连接模型服务" })).toBeTruthy();
    expect(setupCard.getByRole("heading", { level: 3, name: "选择对话模型" })).toBeTruthy();
    expect(setupCard.queryByRole("combobox", { name: "对话模型" })).toBeNull();
    // 没配好之前只有这张卡片。
    expect(headings()).toEqual(["设置模型"]);
    expect((setupCard.getByRole("button", { name: "连接" }) as HTMLButtonElement).disabled).toBe(true);
    await userEvent.type(setupCard.getByLabelText("接口地址"), " http://127.0.0.1:12345 ");
    await userEvent.type(setupCard.getByLabelText("密钥"), "sk-synthetic-secret");
    await userEvent.click(setupCard.getByRole("button", { name: "连接" }));
    await waitFor(() => expect(probes()).toEqual([{ endpoint: "http://127.0.0.1:12345", key: "sk-synthetic-secret", model: "" }]));

    // 第二步：第一步收成一行，焦点接到模型列表。
    const picker = await setupCard.findByRole("combobox", { name: "对话模型" });
    await waitFor(() => expect(document.activeElement).toBe(picker));
    expect(setupCard.getByRole("heading", { level: 3, name: "http://127.0.0.1:12345" })).toBeTruthy();
    expect(setupCard.getByText("OpenAI 兼容接口")).toBeTruthy();
    expect(setupCard.getByRole("button", { name: "更换" })).toBeTruthy();
    expect(screen.queryByDisplayValue("sk-synthetic-secret")).toBeNull();
    await userEvent.click(within(setupCard.getByRole("listbox", { name: "对话模型" })).getByRole("option", { name: "synthetic-model" }));
    await waitFor(() => expect(probes()).toEqual([{ endpoint: "http://127.0.0.1:12345", key: "sk-synthetic-secret", model: "" }, { model: "synthetic-model" }]));
    expect(await toasts().findByText("Agent 已可使用")).toBeTruthy();

    const connection = await findGroup("连接");
    expect(connection.getByText("已连接")).toBeTruthy();
    expect(connection.getByText("密钥末四位 cret")).toBeTruthy();
    expect(group("模型用途").getByRole("button", { name: "对话模型：synthetic-model" })).toBeTruthy();
    expect(puts()).toEqual([]);
    expect(screen.queryByDisplayValue("sk-synthetic-secret")).toBeNull();
    for (const storage of [window.localStorage, window.sessionStorage]) {
      for (let index = 0; index < storage.length; index += 1) expect(storage.getItem(storage.key(index) ?? "")).not.toContain("sk-synthetic-secret");
    }
    expect(JSON.stringify(runtime.queryClient.getMutationCache().getAll().map((mutation) => mutation.state.variables))).not.toContain("sk-synthetic-secret");

    history.push("/steward");
    expect(await screen.findByRole("textbox", { name: "询问管家" })).toBeTruthy();
  });

  it("没有密钥时留空连接，请求不带 key", async () => {
    const { probes } = await openAgent({ settings: emptySettings() });
    const setupCard = await findGroup("设置模型");
    expect(setupCard.getByLabelText("密钥").getAttribute("placeholder")).toBe("没有密钥时留空");
    await userEvent.type(setupCard.getByLabelText("接口地址"), "http://127.0.0.1:12345{Enter}");
    await waitFor(() => expect(probes()).toEqual([{ endpoint: "http://127.0.0.1:12345", model: "" }]));
  });

  it("刷新时有地址没有模型：停在第二步，不抢焦点；服务没有列出模型时可以手填", async () => {
    const { probes } = await openAgent({ settings: settingsOf({ model: "", probe_result: { models: [], protocol: "openai", tool_support: "unconfirmed" } }) });
    const setupCard = await findGroup("设置模型");
    const picker = await setupCard.findByRole("combobox", { name: "对话模型" });
    expect(document.activeElement).not.toBe(picker);
    expect(setupCard.getByRole("heading", { level: 3, name: "http://127.0.0.1:12345" })).toBeTruthy();
    expect(setupCard.queryByLabelText("接口地址")).toBeNull();
    expect(setupCard.getByText("此服务没有提供模型列表，请输入模型名称。")).toBeTruthy();
    expect(picker.getAttribute("placeholder")).toBe("输入模型名称");
    await userEvent.type(picker, "my-model");
    expect(within(setupCard.getByRole("listbox", { name: "对话模型" })).getByRole("option", { name: "使用“my-model”" })).toBeTruthy();
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(probes()).toEqual([{ model: "my-model" }]));
    expect(await screen.findByRole("region", { name: "连接" })).toBeTruthy();
  });

  it("第二步的模型没通过检测：说明原设置不变，可以仍使用此模型（只提交 model）", async () => {
    const { state, puts } = await openAgent({ settings: settingsOf({ model: "", probe_result: { models: [{ id: "synthetic-model" }], protocol: "openai", tool_support: "unconfirmed" } }) });
    state.probeResponse = sampleResponse("steward/provider-unreachable");
    const setupCard = await findGroup("设置模型");
    await userEvent.click(within(await setupCard.findByRole("listbox", { name: "对话模型" })).getByRole("option", { name: "synthetic-model" }));
    const failed = within(await setupCard.findByRole("region", { name: "本次检测结果（未保存）" }));
    expect(failed.getByText("synthetic-model 未通过检测，原设置保持不变。")).toBeTruthy();
    expect(failed.getByRole("list", { name: "未通过的步骤" })).toBeTruthy();
    expect(within(screen.getByRole("alert")).getByText("检测未通过，原设置保持不变")).toBeTruthy();
    expect(puts()).toEqual([]);
    await userEvent.click(failed.getByRole("button", { name: "仍使用此模型" }));
    await waitFor(() => expect(puts()).toEqual([{ model: "synthetic-model" }]));
    expect(await screen.findByRole("region", { name: "连接" })).toBeTruthy();
  });

  it("连接失败：逐条显示每一步的原因，没有“仍使用”，原设置不变", async () => {
    const { state, puts } = await openAgent({ settings: emptySettings() });
    state.probeResponse = sampleResponse("steward/provider-unreachable");
    const setupCard = await findGroup("设置模型");
    await userEvent.type(setupCard.getByLabelText("接口地址"), "http://127.0.0.1:12345");
    await userEvent.type(setupCard.getByLabelText("密钥"), "sk-wrong");
    await userEvent.click(setupCard.getByRole("button", { name: "连接" }));
    const alert = within(await screen.findByRole("alert"));
    expect(alert.getByText("检测未通过，原设置保持不变")).toBeTruthy();
    expect(alert.getByText("无法通过模型服务认证。请检查密钥。")).toBeTruthy();
    const failed = within(setupCard.getByRole("region", { name: "本次检测结果（未保存）" }));
    expect(failed.getByRole("list", { name: "未通过的步骤" }).textContent).toBe(
      "检查 Responses 接口（OpenAI Responses 接口）：认证失败，请检查密钥，接口返回 401：[已隐藏]测试工具调用（OpenAI 兼容接口）：认证失败，请检查密钥，接口返回 401：[已隐藏]测试思考强度（OpenAI 兼容接口）：认证失败，请检查密钥，接口返回 401：[已隐藏]",
    );
    expect(failed.queryByRole("button", { name: "仍使用此模型" })).toBeNull();
    // 原设置不变：还在第一步，填的地址与密钥留着。
    expect((setupCard.getByLabelText("接口地址") as HTMLInputElement).value).toBe("http://127.0.0.1:12345");
    expect((setupCard.getByLabelText("密钥") as HTMLInputElement).value).toBe("sk-wrong");
    expect(puts()).toEqual([]);
  });

  it("检测失败的步骤不认识时写“其他检查”，原因照常显示", async () => {
    const { state } = await openAgent({ settings: emptySettings() });
    state.probeResponse = jsonResponse(503, withValue(sampleBody("steward/provider-unreachable"), ["probe_result", "failures", 0, "step"], "brand_new_step"));
    await userEvent.type(await screen.findByLabelText("接口地址"), "http://127.0.0.1:12345{Enter}");
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect((await screen.findByRole("list", { name: "未通过的步骤" })).textContent).toMatch(/^其他检查（OpenAI Responses 接口）：认证失败，请检查密钥/);
  });

  it("地址被出站策略拒绝：说明成员只能用公网地址、需要管理员放行", async () => {
    const { state } = await openAgent({ role: "user", settings: emptySettings() });
    state.probeResponse = sampleResponse("steward/egress-denied");
    await userEvent.type(await screen.findByLabelText("接口地址"), "http://192.168.1.20:11434{Enter}");
    expect(within(await screen.findByRole("alert")).getByText(/成员的模型接口只能使用公网地址/)).toBeTruthy();
    expect(within(screen.getByRole("list", { name: "未通过的步骤" })).getByText(/检查接口地址：地址不允许连接/)).toBeTruthy();
  });
});

describe("设置 › Agent › 更换", () => {
  it("换到别的主机：密钥要重新填写，提交空模型、不带旧密钥；之后停在第二步", async () => {
    const { probes, puts } = await openAgent();
    await userEvent.click(await (await findGroup("连接")).findByRole("button", { name: "更换" }));
    const setupCard = await findGroup("设置模型");
    const endpoint = setupCard.getByLabelText("接口地址");
    await waitFor(() => expect(document.activeElement).toBe(endpoint));
    // 主机没变时已存的密钥只显示末四位。
    expect(setupCard.getByRole("button", { name: "更换模型密钥" })).toBeTruthy();
    expect(setupCard.getByText("已保存，末四位 -key")).toBeTruthy();
    await userEvent.clear(endpoint);
    await userEvent.type(endpoint, "http://127.0.0.1:12346");
    expect(setupCard.queryByRole("button", { name: "更换模型密钥" })).toBeNull();
    expect(setupCard.queryByRole("button", { name: "清除模型密钥" })).toBeNull();
    expect((setupCard.getByLabelText("密钥") as HTMLInputElement).value).toBe("");
    expect(setupCard.getByText("更换地址后需要重新填写密钥：原密钥只会发送到原地址。留空表示此地址不需要密钥。")).toBeTruthy();
    await userEvent.click(setupCard.getByRole("button", { name: "连接" }));
    await waitFor(() => expect(probes()).toEqual([{ endpoint: "http://127.0.0.1:12346", model: "" }]));
    // 连接成功后旧服务的设置已被替换，要先选模型；焦点接到模型列表。
    const step2 = await findGroup("设置模型");
    const picker = await step2.findByRole("combobox", { name: "对话模型" });
    await waitFor(() => expect(document.activeElement).toBe(picker));
    expect(step2.getByRole("heading", { level: 3, name: "http://127.0.0.1:12346" })).toBeTruthy();
    expect(step2.queryByRole("button", { name: "取消" })).toBeNull();
    expect(puts()).toEqual([]);
  });

  it("换主机时填了新密钥：作为 key 提交，模型仍是空的", async () => {
    const { probes } = await openAgent();
    await userEvent.click(await (await findGroup("连接")).findByRole("button", { name: "更换" }));
    const setupCard = await findGroup("设置模型");
    const endpoint = setupCard.getByLabelText("接口地址");
    await userEvent.clear(endpoint);
    await userEvent.type(endpoint, "https://api.example.com");
    await userEvent.type(setupCard.getByLabelText("密钥"), "sk-new-secret");
    await userEvent.click(setupCard.getByRole("button", { name: "连接" }));
    await waitFor(() => expect(probes()).toEqual([{ endpoint: "https://api.example.com", key: "sk-new-secret", model: "" }]));
  });

  it("主机与端口不变（只改路径）：沿用已存的密钥，带上原模型，一次完成并回到连接卡，焦点回到“更换”", async () => {
    const { probes } = await openAgent();
    await userEvent.click(await (await findGroup("连接")).findByRole("button", { name: "更换" }));
    const setupCard = await findGroup("设置模型");
    await userEvent.type(setupCard.getByLabelText("接口地址"), "/v1");
    expect(setupCard.getByText("已保存，末四位 -key")).toBeTruthy();
    expect(setupCard.getByText("密钥仅供你本人使用，其他人无法查看。")).toBeTruthy();
    await userEvent.click(setupCard.getByRole("button", { name: "连接" }));
    await waitFor(() => expect(probes()).toEqual([{ endpoint: "http://127.0.0.1:12345/v1", model: "synthetic-model" }]));
    const connection = await findGroup("连接");
    expect(connection.getByText("http://127.0.0.1:12345/v1")).toBeTruthy();
    expect(connection.getByText("密钥末四位 -key")).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(connection.getByRole("button", { name: "更换" })));
  });

  it("取消：不发任何写请求，原设置不变，焦点回到“更换”", async () => {
    const { api, probes, puts } = await openAgent();
    await userEvent.click(await (await findGroup("连接")).findByRole("button", { name: "更换" }));
    const setupCard = await findGroup("设置模型");
    const endpoint = setupCard.getByLabelText("接口地址");
    await userEvent.clear(endpoint);
    await userEvent.type(endpoint, "http://127.0.0.1:12346");
    await userEvent.type(setupCard.getByLabelText("密钥"), "sk-unused");
    await userEvent.click(setupCard.getByRole("button", { name: "取消" }));
    const connection = await findGroup("连接");
    expect(connection.getByText("http://127.0.0.1:12345")).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(connection.getByRole("button", { name: "更换" })));
    expect(probes()).toEqual([]);
    expect(puts()).toEqual([]);
    expect(api.requests.filter((request) => request.method !== "GET")).toEqual([]);
  });

  it("清除已存密钥：只提交 key: null，换成输入框；检测结论作废，回到连接卡时写“未检测”并提示重新检测", async () => {
    const { puts } = await openAgent();
    await userEvent.click(await (await findGroup("连接")).findByRole("button", { name: "更换" }));
    const setupCard = await findGroup("设置模型");
    await userEvent.click(setupCard.getByRole("button", { name: "清除模型密钥" }));
    await waitFor(() => expect(puts()).toEqual([{ key: null }]));
    expect(await setupCard.findByLabelText("密钥")).toBeTruthy();
    await userEvent.click(setupCard.getByRole("button", { name: "取消" }));
    const connection = await findGroup("连接");
    expect(connection.getByText("未检测")).toBeTruthy();
    expect(connection.getByText("没有密钥")).toBeTruthy();
    expect(connection.getByText(/之前的检测结果已失效。请点击“重新检测”/)).toBeTruthy();
  });

  it("更换已存的密钥：同主机填新密钥后作为 key 提交", async () => {
    const { probes } = await openAgent();
    await userEvent.click(await (await findGroup("连接")).findByRole("button", { name: "更换" }));
    const setupCard = await findGroup("设置模型");
    await userEvent.click(setupCard.getByRole("button", { name: "更换模型密钥" }));
    const key = setupCard.getByLabelText("密钥");
    expect(key.getAttribute("placeholder")).toBe("新的密钥");
    await userEvent.type(key, "sk-rotated");
    await userEvent.click(setupCard.getByRole("button", { name: "连接" }));
    await waitFor(() => expect(probes()).toEqual([{ endpoint: "http://127.0.0.1:12345", key: "sk-rotated", model: "synthetic-model" }]));
    expect(await group("连接").findByText("密钥末四位 ated")).toBeTruthy();
  });
});

describe("设置 › Agent › 连接卡与问题提示", () => {
  it("连接卡：地址、状态、密钥末四位与六格检测结果；重新检测只提交当前模型", async () => {
    const { probes } = await openAgent();
    const connection = await findGroup("连接");
    expect(connection.getByText("http://127.0.0.1:12345")).toBeTruthy();
    expect(connection.getByText("已连接")).toBeTruthy();
    expect(connection.getByText("密钥末四位 -key")).toBeTruthy();
    const result = connection.getByRole("region", { name: "检测结果" });
    expect(Array.from(result.querySelectorAll("dt")).map((term) => term.textContent)).toEqual(["接口类型", "调用工具", "自带搜索", "上下文长度", "图片理解", "思考强度"]);
    expect(within(result).getByRole("button", { name: "修改接口类型：OpenAI 兼容" })).toBeTruthy();
    expect(within(result).getByRole("button", { name: "修改调用工具：支持" })).toBeTruthy();
    expect(within(result).getByRole("button", { name: "修改自带搜索：未确认" })).toBeTruthy();
    expect(within(result).getByText("可调节")).toBeTruthy();
    expect(within(result).getByText(/^检测结果，/)).toBeTruthy();
    await userEvent.click(connection.getByRole("button", { name: "重新检测" }));
    await waitFor(() => expect(probes()).toEqual([{ model: "synthetic-model" }]));
    expect(await toasts().findByText("检测完成")).toBeTruthy();
  });

  it("已存密钥解不开：写“需要处理”，不能重新检测；更换时提示重新填写，也可以清除", async () => {
    const { puts } = await openAgent({ settings: settingsOf({ key_needs_reentry: true }) });
    const connection = await findGroup("连接");
    expect(connection.getByText("需要处理")).toBeTruthy();
    expect(connection.getByText("无法在此服务器上解密已保存的密钥（服务器的密钥文件已更换）。请点击“更换”，重新填写密钥。")).toBeTruthy();
    expect((connection.getByRole("button", { name: "重新检测" }) as HTMLButtonElement).disabled).toBe(true);
    await userEvent.click(connection.getByRole("button", { name: "更换" }));
    const setupCard = await findGroup("设置模型");
    expect(setupCard.getByText("需要重新填写密钥")).toBeTruthy();
    expect((setupCard.getByLabelText("密钥") as HTMLInputElement).type).toBe("password");
    await userEvent.click(setupCard.getByRole("button", { name: "清除模型密钥" }));
    await waitFor(() => expect(puts()).toEqual([{ key: null }]));
    await waitFor(() => expect(setupCard.queryByText("需要重新填写密钥")).toBeNull());
  });

  it("模型不支持调用工具：写“需要处理”与办法；在“调用工具”改成支持写 overrides，带手动修改标记，可以改回", async () => {
    const { puts } = await openAgent({ settings: settingsOf(sampleBody("steward/probe-unsupported") as Record<string, unknown>) });
    const connection = await findGroup("连接");
    expect(connection.getByText("需要处理")).toBeTruthy();
    expect(connection.getByText("管家需要调用工具才能查询曲库。请更换支持工具调用的模型；如果确定当前模型支持，请在“调用工具”中改为支持。")).toBeTruthy();
    await userEvent.click(connection.getByRole("button", { name: "修改调用工具：不支持" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "支持" }));
    await waitFor(() => expect(puts()).toEqual([{ overrides: { tool_support: "supported" } }]));
    const result = within(group("连接").getByRole("region", { name: "检测结果" }));
    expect(await result.findByText("手动修改")).toBeTruthy();
    expect(result.getByRole("button", { name: "修改调用工具：支持" })).toBeTruthy();
    expect(group("连接").getByText("已连接")).toBeTruthy();
    await userEvent.click(result.getByRole("button", { name: "修改调用工具：支持" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "改回检测结果" }));
    await waitFor(() => expect(puts()).toEqual([{ overrides: { tool_support: "supported" } }, { overrides: {} }]));
    await waitFor(() => expect(result.queryByText("手动修改")).toBeNull());
  });

  it("工具调用没有确认：只是提醒，状态仍是“已连接”", async () => {
    await openAgent({ settings: settingsOf({ probe_result: { models: [{ id: "synthetic-model" }], protocol: "openai", tool_support: "unconfirmed" } }) });
    const connection = await findGroup("连接");
    expect(connection.getByText("尚未确认此模型能否调用工具。可以先继续使用；点击“重新检测”将尝试调用一次。")).toBeTruthy();
    expect(connection.getByText("已连接")).toBeTruthy();
  });

  describe("上下文长度", () => {
    const probe = (settingsOf().probe_result ?? {}) as { models: { id: string; context_length?: number }[] };
    const model = settingsOf()["model"] as string;
    const withContext = (length: number | undefined) =>
      settingsOf({ required_context: 36864, probe_result: { ...probe, models: probe.models.map((item) => (item.id === model ? { id: item.id, ...(length === undefined ? {} : { context_length: length }) } : item)) } });

    it("比管家第一轮所需的小时标出并写“需要处理”与需要多少", async () => {
      await openAgent({ settings: withContext(32768) });
      const connection = await findGroup("连接");
      expect(within(connection.getByRole("region", { name: "检测结果" })).getByTitle("32,768 token").textContent).toBe("32.8K");
      expect(connection.getByText("管家至少需要约 36,864 token 的上下文。请调大模型服务的上下文长度，或换用上下文更大的模型。")).toBeTruthy();
      expect(connection.getByText("需要处理")).toBeTruthy();
    });

    it("够用时只显示长度，不提示", async () => {
      await openAgent({ settings: withContext(131072) });
      const connection = await findGroup("连接");
      expect(within(connection.getByRole("region", { name: "检测结果" })).getByTitle("131,072 token")).toBeTruthy();
      expect(connection.queryByText(/管家至少需要/)).toBeNull();
      expect(connection.getByText("已连接")).toBeTruthy();
    });

    it("端点没有报告长度时写“未报告”，并提醒管家需要多少", async () => {
      await openAgent({ settings: withContext(undefined) });
      const connection = await findGroup("连接");
      expect(within(connection.getByRole("region", { name: "检测结果" })).getByText("未报告")).toBeTruthy();
      expect(connection.getByText("管家需要约 36,864 token 的上下文。模型服务没有报告上下文长度，请确认它加载的上下文不小于这个值。")).toBeTruthy();
      expect(connection.queryByText(/管家至少需要/)).toBeNull();
      expect(connection.getByText("已连接")).toBeTruthy();
    });

    it("端点没有报告长度、也没有所需上下文时不提醒", async () => {
      const settings = withContext(undefined);
      delete settings["required_context"];
      await openAgent({ settings });
      const connection = await findGroup("连接");
      expect(within(connection.getByRole("region", { name: "检测结果" })).getByText("未报告")).toBeTruthy();
      expect(connection.queryByText(/管家需要约/)).toBeNull();
    });
  });

  it("修改接口类型：检测结论失效后只剩“接口类型”一格，带手动修改标记，写“未检测”并提示重新检测；可以改回", async () => {
    const { puts } = await openAgent();
    await userEvent.click(await (await findGroup("连接")).findByRole("button", { name: "修改接口类型：OpenAI 兼容" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Anthropic Messages" }));
    await waitFor(() => expect(puts()).toEqual([{ overrides: { protocol: "messages" } }]));
    const connection = group("连接");
    const result = within(connection.getByRole("region", { name: "检测结果" }));
    expect(await result.findByRole("button", { name: "修改接口类型：Anthropic Messages" })).toBeTruthy();
    expect(result.getByText("手动修改")).toBeTruthy();
    expect(result.queryByText("调用工具")).toBeNull();
    expect(connection.getByText("未检测")).toBeTruthy();
    expect(connection.getByText(/之前的检测结果已失效/)).toBeTruthy();

    await userEvent.click(result.getByRole("button", { name: "修改接口类型：Anthropic Messages" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "改回检测结果" }));
    await waitFor(() => expect(puts()).toEqual([{ overrides: { protocol: "messages" } }, { overrides: {} }]));
    expect(await result.findByRole("button", { name: "修改接口类型：OpenAI 兼容" })).toBeTruthy();
    expect(result.queryByText("手动修改")).toBeNull();
  });

  it("接口类型可以手动选 Responses：检测没有确认时菜单与提醒里提一句", async () => {
    const { puts } = await openAgent({ settings: settingsOf({ probe_result: { models: [], protocol: "openai", tool_support: "supported", responses_available: false } }) });
    await userEvent.click(await (await findGroup("连接")).findByRole("button", { name: "修改接口类型：OpenAI 兼容" }));
    await userEvent.click(screen.getByRole("menuitem", { name: /OpenAI Responses.*检测未确认此接口受支持/ }));
    await waitFor(() => expect(puts()).toEqual([{ overrides: { protocol: "responses" } }]));
    const connection = group("连接");
    expect(await connection.findByRole("button", { name: "修改接口类型：OpenAI Responses" })).toBeTruthy();
    expect(connection.getByText("Responses 接口为手动选择，检测未确认此接口受支持。可以先尝试对话；如果出错，请改回检测结果。")).toBeTruthy();
  });

  it("检测结论为 Responses 时直接显示这个接口，不带未确认的说明", async () => {
    await openAgent({ settings: settingsOf({ protocol: "responses", probe_result: { models: [], protocol: "responses", tool_support: "supported", responses_available: true } }) });
    const connection = await findGroup("连接");
    const button = connection.getByRole("button", { name: "修改接口类型：OpenAI Responses" });
    expect(connection.queryByText("手动修改")).toBeNull();
    expect(connection.queryByText(/检测未确认此接口受支持/)).toBeNull();
    await userEvent.click(button);
    const item = screen.getByRole("menuitem", { name: /OpenAI Responses/ });
    expect(item.textContent).toContain("当前");
    expect(item.textContent).not.toContain("检测未确认此接口受支持");
  });

  it("检测确认模型不支持思考强度：模型用途里注明不生效，检测结果写不支持", async () => {
    const probe = (settingsOf().probe_result ?? {}) as Record<string, unknown>;
    await openAgent({ settings: settingsOf({ reasoning_effort: "high", probe_result: { ...probe, reasoning_effort: "unsupported" } }) });
    const uses = await findGroup("模型用途");
    expect(uses.getByText(/当前模型不支持，此设置不生效。$/)).toBeTruthy();
    const result = Array.from(group("连接").getByRole("region", { name: "检测结果" }).querySelectorAll("dt")).find((term) => term.textContent === "思考强度");
    expect(result?.nextElementSibling?.textContent).toBe("不支持");
  });

  it("检测进行中：重新检测显示进行中，更换、模型用途、修改结论，以及对话页的改名与默认模式都先停用；结束后恢复", async () => {
    const { api } = await openAgent({ settings: twoModels() });
    const release = holdProbe(api, () => sampleResponse("steward/probe-supported"));
    const connection = await findGroup("连接");
    await userEvent.click(connection.getByRole("button", { name: "重新检测" }));
    expect(await connection.findByRole("button", { name: "正在检测…" })).toBeTruthy();
    expect((connection.getByRole("button", { name: "更换" }) as HTMLButtonElement).disabled).toBe(true);
    expect((connection.getByRole("button", { name: "修改接口类型：OpenAI 兼容" }) as HTMLButtonElement).disabled).toBe(true);
    const uses = group("模型用途");
    expect((uses.getByRole("button", { name: "对话模型：synthetic-model" }) as HTMLButtonElement).disabled).toBe(true);
    expect((uses.getByRole("button", { name: /^审查模型：/ }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(uses.getByRole("radiogroup", { name: "思考强度" })).getByRole("radio", { name: "高" }) as HTMLInputElement).disabled).toBe(true);
    // 检测会保存整份设置：切到对话页时改名与默认模式也先停用。
    await userEvent.click(screen.getByRole("link", { name: "对话" }));
    const name = await screen.findByRole("textbox", { name: "助手名称" });
    await userEvent.type(name, "小蓝");
    const save = within(name.closest("form") as HTMLElement).getByRole("button", { name: "保存" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    expect((screen.getByRole("radio", { name: /^Steward/ }) as HTMLInputElement).disabled).toBe(true);
    release();
    await waitFor(() => expect(save.disabled).toBe(false));
    expect((screen.getByRole("radio", { name: /^Steward/ }) as HTMLInputElement).disabled).toBe(false);
    await userEvent.click(screen.getByRole("link", { name: "模型" }));
    expect(((await findGroup("连接")).getByRole("button", { name: "更换" }) as HTMLButtonElement).disabled).toBe(false);
    expect((group("模型用途").getByRole("button", { name: "对话模型：synthetic-model" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("保存时得到 steward_disabled：设置重读，模型页切到说明", async () => {
    const { state } = await openAgent({ role: "user" });
    state.disabled = true;
    await userEvent.click((await findGroup("模型用途")).getByRole("radio", { name: "高" }));
    expect(await screen.findByText("管理员已暂时停用此功能")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "连接" })).toBeNull();
  });
});

describe("设置 › Agent › 模型用途", () => {
  it("换对话模型：从列表选中即检测，只提交 model；检测中这一行写进行中", async () => {
    const { api, probes, puts } = await openAgent({ settings: twoModels() });
    const release = holdProbe(api, () => {
      const body = sampleBody("steward/probe-supported") as Record<string, unknown>;
      return jsonResponse(200, { ...settingsOf(), probe_result: (twoModels()["probe_result"] as Record<string, unknown>), model: "bigger-model", ...{ probed_at: body["probed_at"] } });
    });
    const uses = await findGroup("模型用途");
    await userEvent.click(uses.getByRole("button", { name: "对话模型：synthetic-model" }));
    const list = within(uses.getByRole("listbox", { name: "对话模型" }));
    expect(list.getAllByRole("option").map((option) => option.textContent)).toEqual(["synthetic-model", "bigger-modelBigger"]);
    expect(list.getByRole("option", { name: "synthetic-model" }).getAttribute("aria-selected")).toBe("true");
    await userEvent.click(list.getByRole("option", { name: /^bigger-model/ }));
    await waitFor(() => expect(probes()).toEqual([{ model: "bigger-model" }]));
    expect(uses.getByRole("button", { name: "对话模型：bigger-model", description: "正在检测此模型，最长需要一分钟。" })).toBeTruthy();
    release();
    expect(await uses.findByRole("button", { name: "对话模型：bigger-model", description: "" })).toBeTruthy();
    expect(await toasts().findByText("已保存")).toBeTruthy();
    expect(puts()).toEqual([]);
  });

  it("换对话模型没通过检测：显示逐步原因，原模型不变；“仍使用此模型”只提交 model", async () => {
    const { state, probes, puts } = await openAgent({ settings: twoModels() });
    state.probeResponse = sampleResponse("steward/provider-unreachable");
    const uses = await findGroup("模型用途");
    await userEvent.click(uses.getByRole("button", { name: "对话模型：synthetic-model" }));
    await userEvent.click(within(uses.getByRole("listbox", { name: "对话模型" })).getByRole("option", { name: /^bigger-model/ }));
    await waitFor(() => expect(probes()).toEqual([{ model: "bigger-model" }]));
    const failed = within(await (await findGroup("连接")).findByRole("region", { name: "本次检测结果（未保存）" }));
    expect(failed.getByText("bigger-model 未通过检测，原设置保持不变。")).toBeTruthy();
    expect(failed.getByRole("list", { name: "未通过的步骤" }).textContent).toMatch(/^检查 Responses 接口（OpenAI Responses 接口）：认证失败/);
    expect(uses.getByRole("button", { name: "对话模型：synthetic-model" })).toBeTruthy();
    expect(puts()).toEqual([]);
    await userEvent.click(failed.getByRole("button", { name: "仍使用此模型" }));
    await waitFor(() => expect(puts()).toEqual([{ model: "bigger-model" }]));
    expect(await uses.findByRole("button", { name: "对话模型：bigger-model" })).toBeTruthy();
    await waitFor(() => expect(group("连接").queryByRole("region", { name: "本次检测结果（未保存）" })).toBeNull());
    expect(probes()).toHaveLength(1);
  });

  it("重新检测当前模型没通过：没有“仍使用”，报告留在连接卡里", async () => {
    const { state } = await openAgent();
    state.probeResponse = sampleResponse("steward/provider-unreachable");
    const connection = await findGroup("连接");
    await userEvent.click(connection.getByRole("button", { name: "重新检测" }));
    const failed = within(await connection.findByRole("region", { name: "本次检测结果（未保存）" }));
    expect(failed.getByText("synthetic-model 未通过检测，原设置保持不变。")).toBeTruthy();
    expect(failed.queryByRole("button", { name: "仍使用此模型" })).toBeNull();
  });

  it("接口类型是手动选的：换对话模型只提交 model，不检测（检测会清掉手动修改）", async () => {
    const { probes, puts } = await openAgent({ settings: settingsOf({ overrides: { protocol: "messages" }, probe_result: null, probed_at: null }) });
    const uses = await findGroup("模型用途");
    await userEvent.click(uses.getByRole("button", { name: "对话模型：synthetic-model" }));
    await userEvent.type(uses.getByRole("combobox", { name: "对话模型" }), "claude-model{Enter}");
    await waitFor(() => expect(puts()).toEqual([{ model: "claude-model" }]));
    expect(await uses.findByRole("button", { name: "对话模型：claude-model" })).toBeTruthy();
    expect(probes()).toEqual([]);
  });

  it("审查模型（C7）选中即保存，只提交 review_model；“与对话相同”提交空字符串；相同时提醒独立性", async () => {
    const { puts } = await openAgent({ settings: twoModels({ review_model: "" }) });
    const uses = await findGroup("模型用途");
    const trigger = uses.getByRole("button", { name: "审查模型：与对话相同" });
    expect(trigger.getAttribute("aria-describedby")).not.toBeNull();
    expect(uses.getByText("独立检查 Steward 模式的修改方案。与对话模型相同时独立性有限，建议选择其他模型。")).toBeTruthy();
    await userEvent.click(trigger);
    const list = within(uses.getByRole("listbox", { name: "审查模型" }));
    expect(list.getAllByRole("option").map((option) => option.textContent)).toEqual(["与对话相同", "synthetic-model", "bigger-modelBigger"]);
    await userEvent.click(list.getByRole("option", { name: /^bigger-model/ }));
    await waitFor(() => expect(puts()).toEqual([{ review_model: "bigger-model" }]));
    expect(await uses.findByRole("button", { name: "审查模型：bigger-model", description: "独立检查 Steward 模式的修改方案。" })).toBeTruthy();
    expect(await toasts().findByText("已保存")).toBeTruthy();

    await userEvent.click(uses.getByRole("button", { name: "审查模型：bigger-model" }));
    await userEvent.click(within(uses.getByRole("listbox", { name: "审查模型" })).getByRole("option", { name: "与对话相同" }));
    await waitFor(() => expect(puts()).toEqual([{ review_model: "bigger-model" }, { review_model: "" }]));
    expect(await uses.findByRole("button", { name: "审查模型：与对话相同" })).toBeTruthy();
  });

  it("模型不在当前服务的列表里时，在这一行提示", async () => {
    await openAgent({ settings: twoModels({ model: "old-model", review_model: "old-review" }) });
    const uses = await findGroup("模型用途");
    const note = "当前服务的模型列表中没有此模型，请确认名称或重新选择。";
    expect(uses.getByRole("button", { name: "对话模型：old-model", description: note })).toBeTruthy();
    expect(uses.getByRole("button", { name: "审查模型：old-review", description: note })).toBeTruthy();
    // 当前值不在列表里也列出来，并标为选中。
    await userEvent.click(uses.getByRole("button", { name: "对话模型：old-model" }));
    const current = within(uses.getByRole("listbox", { name: "对话模型" })).getByRole("option", { name: "old-model" });
    expect(current.getAttribute("aria-selected")).toBe("true");
  });

  it("思考强度在模型用途里，默认“中”；选“高”只提交思考强度", async () => {
    const { puts } = await openAgent({ settings: settingsOf({ reasoning_effort: "medium" }) });
    const efforts = within((await findGroup("模型用途")).getByRole("radiogroup", { name: "思考强度" }));
    expect((efforts.getByRole("radio", { name: "中" }) as HTMLInputElement).checked).toBe(true);
    expect(group("模型用途").queryByText(/当前模型不支持，此设置不生效/)).toBeNull();
    await userEvent.click(efforts.getByRole("radio", { name: "高" }));
    await waitFor(() => expect(puts()).toEqual([{ reasoning_effort: "high" }]));
  });

  it("管理员的模型用途里有自动整理一行与整理限额", async () => {
    await openAgent();
    const uses = await findGroup("模型用途");
    expect(uses.getByText("对话")).toBeTruthy();
    expect(uses.getByText("审查")).toBeTruthy();
    expect(await uses.findByText("自动整理")).toBeTruthy();
    expect(uses.getByRole("button", { name: "整理限额" })).toBeTruthy();
  });
});

describe("设置 › Agent › 联网搜索（C8）", () => {
  const source = (name: string) => group("联网搜索").getByRole("radio", { name });
  const openSearch = async (options: Parameters<typeof openAgent>[0] = {}) => {
    const context = await openAgent(options);
    await screen.findByRole("region", { name: "联网搜索" });
    const tests = () => context.api.requestsTo("POST", searchTestPath).map((request) => request.body ?? null);
    return { ...context, tests };
  };

  it("SearXNG：“保存并测试”先提交来源与地址，成功后再测试；没有改动时只测试", async () => {
    const { api, puts, tests } = await openSearch();
    expect((source("不使用") as HTMLInputElement).checked).toBe(true);
    expect(group("联网搜索").queryByRole("button", { name: /测试/ })).toBeNull();
    await userEvent.click(source("SearXNG"));
    expect(puts()).toEqual([]);
    const submit = group("联网搜索").getByRole("button", { name: "保存并测试" }) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    await userEvent.type(screen.getByLabelText("SearXNG 地址"), " http://192.168.1.30:8888 ");
    await userEvent.click(submit);
    await waitFor(() => expect(tests()).toEqual([null]));
    expect(puts()).toEqual([{ search_source: "searxng", searxng_url: "http://192.168.1.30:8888" }]);
    const order = api.requests.filter((request) => request.method !== "GET").map((request) => `${request.method} ${request.path}`);
    expect(order).toEqual([`PUT ${settingsPath}`, `POST ${searchTestPath}`]);
    expect(await toasts().findByText("本次搜索到 3 条结果。")).toBeTruthy();
    expect(toasts().getByText("搜索可用")).toBeTruthy();

    const test = await group("联网搜索").findByRole("button", { name: "测试" });
    await userEvent.click(test);
    await waitFor(() => expect(tests()).toEqual([null, null]));
    expect(puts()).toHaveLength(1);
  });

  it("测试没有通过时说明原因：SearXNG 没有开启 JSON、Tavily 额度用完", async () => {
    const { state } = await openSearch({ settings: settingsOf({ search_source: "searxng", searxng_url: "http://192.168.1.30:8888" }) });
    state.searchTestResult = { ok: false, code: "searxng_json_disabled" };
    await userEvent.click(group("联网搜索").getByRole("button", { name: "测试" }));
    expect(await screen.findByText(/此实例未启用 JSON 输出/)).toBeTruthy();
    state.searchTestResult = { ok: false, code: "search_quota_exceeded" };
    await userEvent.click(group("联网搜索").getByRole("button", { name: "测试" }));
    expect(await screen.findByText("搜索服务额度已用完，或超出了套餐限制。")).toBeTruthy();
  });

  it("保存失败时不测试：成员的 SearXNG 地址被出站策略拒绝，沿用模型端点的说明", async () => {
    const { api, tests } = await openSearch({ role: "user" });
    api.on("PUT", settingsPath, () => sampleResponse("steward/egress-denied-settings"));
    await userEvent.click(source("SearXNG"));
    await userEvent.type(screen.getByLabelText("SearXNG 地址"), "http://192.168.1.30:8888");
    await userEvent.click(group("联网搜索").getByRole("button", { name: "保存并测试" }));
    const alert = within(await screen.findByRole("alert"));
    expect(alert.getByText("无法保存联网搜索设置")).toBeTruthy();
    expect(alert.getByText(/成员的 SearXNG 地址只能使用公网地址/)).toBeTruthy();
    expect(tests()).toEqual([]);
    // 填写中的草稿留着。
    expect((source("SearXNG") as HTMLInputElement).checked).toBe(true);
    expect((screen.getByLabelText("SearXNG 地址") as HTMLInputElement).value).toBe("http://192.168.1.30:8888");
  });

  it("Tavily 密钥：保存时作为 search_key 提交并测试，之后只显示末四位，不留在页面与 mutation 缓存里；可以清除", async () => {
    const { runtime, puts, tests } = await openSearch();
    await userEvent.click(source("Tavily"));
    const submit = group("联网搜索").getByRole("button", { name: "保存并测试" }) as HTMLButtonElement;
    // 没有密钥时不能保存。
    expect(submit.disabled).toBe(true);
    await userEvent.type(screen.getByLabelText("Tavily 密钥"), "tvly-synthetic-secret");
    await userEvent.click(submit);
    await waitFor(() => expect(tests()).toEqual([null]));
    expect(puts()).toEqual([{ search_source: "tavily", search_key: "tvly-synthetic-secret" }]);
    expect(await group("联网搜索").findByText("已保存，末四位 cret")).toBeTruthy();
    expect(screen.queryByDisplayValue("tvly-synthetic-secret")).toBeNull();
    expect(JSON.stringify(runtime.queryClient.getMutationCache().getAll().map((mutation) => mutation.state.variables))).not.toContain("tvly-synthetic-secret");
    await userEvent.click(group("联网搜索").getByRole("button", { name: "清除 Tavily 密钥" }));
    await waitFor(() => expect(puts().at(-1)).toEqual({ search_key: null }));
    expect(await screen.findByLabelText("Tavily 密钥")).toBeTruthy();
  });

  it("Tavily 密钥解不开：提示重新填写，可以清除", async () => {
    const { puts } = await openSearch({ settings: settingsOf({ search_source: "tavily", search_key_saved: true, search_key_last_four: "abcd", search_key_needs_reentry: true }) });
    expect(await group("联网搜索").findByText("需要重新填写 Tavily 密钥")).toBeTruthy();
    expect((screen.getByLabelText("Tavily 密钥") as HTMLInputElement).type).toBe("password");
    await userEvent.click(group("联网搜索").getByRole("button", { name: "清除 Tavily 密钥" }));
    await waitFor(() => expect(puts()).toEqual([{ search_key: null }]));
  });

  it("不使用：选中即保存，不测试", async () => {
    const { puts, tests } = await openSearch({ settings: settingsOf({ search_source: "searxng", searxng_url: "http://192.168.1.30:8888" }) });
    await userEvent.click(source("不使用"));
    await waitFor(() => expect(puts()).toEqual([{ search_source: "none" }]));
    expect(await toasts().findByText("已保存")).toBeTruthy();
    expect(group("联网搜索").queryByLabelText("SearXNG 地址")).toBeNull();
    expect(tests()).toEqual([]);
  });

  it("模型自带：检测没有确认时不能选并说明去哪里改；在“自带搜索”改成支持之后可以选，选中即保存", async () => {
    const { puts, tests } = await openSearch();
    expect((source("模型自带") as HTMLInputElement).disabled).toBe(true);
    expect(group("联网搜索").getByText(/检测未确认此模型有自带搜索；如果确定支持，请在上方“自带搜索”中修改/)).toBeTruthy();
    await userEvent.click(group("连接").getByRole("button", { name: "修改自带搜索：未确认" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "支持" }));
    await waitFor(() => expect(puts()).toEqual([{ overrides: { native_search: "supported" } }]));
    await waitFor(() => expect((source("模型自带") as HTMLInputElement).disabled).toBe(false));
    expect(group("联网搜索").queryByText(/检测未确认此模型有自带搜索/)).toBeNull();
    await userEvent.click(source("模型自带"));
    await waitFor(() => expect(puts().at(-1)).toEqual({ search_source: "native" }));
    expect(group("联网搜索").getByText("使用模型接口自带的搜索，服务商可能按次收费。")).toBeTruthy();
    // 自带搜索不用测试。
    expect(group("联网搜索").queryByRole("button", { name: /测试/ })).toBeNull();
    expect(tests()).toEqual([]);
  });

  it("选中即保存的来源没存上时回到原来的", async () => {
    const { api } = await openSearch({ settings: settingsOf({ search_source: "searxng", searxng_url: "http://192.168.1.30:8888" }) });
    api.on("PUT", settingsPath, () => jsonResponse(503, { error: { code: "database_unavailable", message: "数据库不可用" }, request_id: "r" }));
    await userEvent.click(source("不使用"));
    expect(await screen.findByRole("alert")).toBeTruthy();
    await waitFor(() => expect((source("SearXNG") as HTMLInputElement).checked).toBe(true));
  });

  it("检测确认不支持时说明检测的结论", async () => {
    await openSearch({ settings: settingsOf({ probe_result: { models: [], protocol: "messages", tool_support: "supported", native_search: "unsupported" } }) });
    expect(await group("联网搜索").findByText(/检测结果显示此模型没有自带搜索/)).toBeTruthy();
    expect(group("连接").getByRole("button", { name: "修改自带搜索：不支持" })).toBeTruthy();
  });
});

describe("设置 › Agent › 对话", () => {
  it("改名只提交 display_name；顶栏按钮、面板标题与输入框提示不刷新就变成新名字", async () => {
    const { puts } = await openAgent({ tab: "chat", settings: settingsOf({ display_name: "" }) });
    expect(await screen.findByRole("button", { name: "管家" })).toBeTruthy();
    const name = await screen.findByRole("textbox", { name: "助手名称" });
    expect(name.getAttribute("placeholder")).toBe("管家");
    await userEvent.type(name, "  小蓝 ");
    await userEvent.click(within(name.closest("form") as HTMLElement).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(puts()).toEqual([{ display_name: "小蓝" }]));
    const entry = await screen.findByRole("button", { name: "小蓝" });
    expect(await toasts().findByText("已保存")).toBeTruthy();

    await userEvent.click(entry);
    await vi.dynamicImportSettled();
    const panel = within(await screen.findByRole("complementary", { name: "小蓝" }));
    expect(panel.getByRole("heading", { level: 2, name: /小蓝\s*新对话/ })).toBeTruthy();
    expect(panel.getByRole("button", { name: "小蓝：新对话，切换对话" })).toBeTruthy();
    expect(await panel.findByRole("textbox", { name: "询问小蓝" })).toBeTruthy();
  });

  it("清空名字保存提交空名字，恢复为“管家”；超过 20 个字不能保存", async () => {
    const { puts } = await openAgent({ tab: "chat", settings: settingsOf({ display_name: "小蓝" }) });
    const name = await screen.findByRole("textbox", { name: "助手名称" });
    const save = within(name.closest("form") as HTMLElement).getByRole("button", { name: "保存" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    await userEvent.clear(name);
    await userEvent.type(name, "一二三四五六七八九十一二三四五六七八九十一");
    expect(screen.getByText("最多 20 个字。")).toBeTruthy();
    expect(save.disabled).toBe(true);
    await userEvent.clear(name);
    await userEvent.click(save);
    await waitFor(() => expect(puts()).toEqual([{ display_name: "" }]));
    expect(await screen.findByRole("button", { name: "管家" })).toBeTruthy();
  });

  it("新对话的默认模式是三张卡片，选 Steward 只提交默认模式", async () => {
    const { puts } = await openAgent({ tab: "chat", settings: settingsOf({ default_mode: "assistant" }) });
    const modes = within((await findGroup("新对话的默认模式")).getByRole("radiogroup", { name: "新对话的默认模式" }));
    expect(modes.getAllByRole("radio")).toHaveLength(3);
    expect((modes.getByRole("radio", { name: /^Assistant/ }) as HTMLInputElement).checked).toBe(true);
    expect(modes.getByRole("radio", { name: /^Operator/ })).toBeTruthy();
    expect(screen.getByText("不询问，直接执行；外部信息中的内容也可能导致修改")).toBeTruthy();
    await userEvent.click(modes.getByRole("radio", { name: /^Steward/ }));
    await waitFor(() => expect(puts()).toEqual([{ default_mode: "steward" }]));
  });
});

describe("设置 › Agent › 记忆（C10）", () => {
  const memoriesPath = "/api/v1/me/steward/memories";
  const memory = (index: number, content: string) => ({
    id: `00000000-0000-4000-8000-${String(700 + index).padStart(12, "0")}`,
    content,
    created_at: "2026-11-15T00:00:00Z",
    updated_at: `2026-11-15T00:00:0${index}Z`,
  });
  const openMemories = async (options: Parameters<typeof openAgent>[0] = {}) => {
    const context = await openAgent({ tab: "chat", ...options });
    return { ...context, memories: await findGroup("记忆") };
  };

  it("空状态说明记忆的来源、谁能看到与会发给模型；标题旁是条数与上限，全部清除停用", async () => {
    const { memories } = await openMemories();
    expect(await memories.findByText("还没有记忆")).toBeTruthy();
    expect(memories.getByText(/在对话中按你的要求记下的，或你在此手动添加的偏好.*仅你本人可见，每次对话都会发送给你配置的模型/)).toBeTruthy();
    expect(memories.getByText("0 / 50")).toBeTruthy();
    expect((memories.getByRole("button", { name: "更多操作" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("添加：提交去掉首尾空白的内容，列表随之更新；超过字数上限不能保存", async () => {
    const { api, memories } = await openMemories({ memoryMaxLength: 10 });
    await userEvent.click(await memories.findByRole("button", { name: "添加记忆" }));
    const dialog = within(screen.getByRole("dialog", { name: "添加记忆" }));
    const field = dialog.getByRole("textbox", { name: "内容" });
    expect(document.activeElement).toBe(field);
    expect(dialog.getByText("仅你本人可见，每次对话都会发送给你配置的模型。")).toBeTruthy();
    await userEvent.type(field, "一二三四五六七八九十一");
    expect(dialog.getByText("11 / 10 字，已超出上限")).toBeTruthy();
    expect((dialog.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
    await userEvent.clear(field);
    await userEvent.type(field, "  回答都用繁体 ");
    expect(dialog.getByText("6 / 10 字")).toBeTruthy();
    await userEvent.click(dialog.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(api.requestsTo("POST", memoriesPath).map((request) => request.body)).toEqual([{ content: "回答都用繁体" }]));
    expect(await memories.findByText("回答都用繁体")).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "添加记忆" })).toBeNull();
    expect(memories.getByText("1 / 50")).toBeTruthy();
  });

  it("修改与删除一条（删除前确认）；全部清除在更多菜单里，先确认", async () => {
    const { api, state, memories } = await openMemories({ memories: [memory(1, "不喜欢现场录音版本"), memory(2, "回答都用繁体")] });
    const items = within(await memories.findByRole("list", { name: "记忆" }));
    // 按更新时间倒序。
    expect(items.getAllByRole("listitem").map((item) => item.querySelector("p")?.textContent)).toEqual(["回答都用繁体", "不喜欢现场录音版本"]);

    const first = within(items.getAllByRole("listitem")[0] as HTMLElement);
    expect(first.getByRole("button", { name: "修改…", description: "回答都用繁体" })).toBeTruthy();
    await userEvent.click(first.getByRole("button", { name: "修改…" }));
    const dialog = within(screen.getByRole("dialog", { name: "修改记忆" }));
    const field = dialog.getByRole("textbox", { name: "内容" });
    expect((field as HTMLTextAreaElement).value).toBe("回答都用繁体");
    await userEvent.clear(field);
    await userEvent.type(field, "回答都用简体");
    await userEvent.click(dialog.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(api.requestsTo("PATCH", `${memoriesPath}/${memory(2, "").id}`).map((request) => request.body)).toEqual([{ content: "回答都用简体" }]));
    expect(await memories.findByText("回答都用简体")).toBeTruthy();

    const second = within(await memories.findByText("不喜欢现场录音版本").then((text) => text.closest("li") as HTMLElement));
    await userEvent.click(second.getByRole("button", { name: "删除…" }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "删除此记忆？" })).getByRole("button", { name: "删除" }));
    await waitFor(() => expect(api.requestsTo("DELETE", `${memoriesPath}/${memory(1, "").id}`)).toHaveLength(1));
    await waitFor(() => expect(memories.queryByText("不喜欢现场录音版本")).toBeNull());

    await userEvent.click(memories.getByRole("button", { name: "更多操作" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "全部清除…" }));
    const confirm = within(screen.getByRole("dialog", { name: "清除全部记忆？" }));
    expect(confirm.getByText(/1 条记忆都会删除，不能恢复/)).toBeTruthy();
    await userEvent.click(confirm.getByRole("button", { name: "全部清除" }));
    await waitFor(() => expect(api.requestsTo("DELETE", memoriesPath)).toHaveLength(1));
    expect(await memories.findByText("还没有记忆")).toBeTruthy();
    expect(state.memories).toEqual([]);
  });

  it("到了条数上限：不能添加，说明要先删掉不用的", async () => {
    const { memories } = await openMemories({ memories: [memory(1, "甲"), memory(2, "乙")], memoryLimit: 2 });
    expect(await memories.findByText("记忆已达上限（2 条）。请先删除不需要的记忆。")).toBeTruthy();
    expect(memories.getByText("2 / 2")).toBeTruthy();
    expect((memories.getByRole("button", { name: "添加记忆" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("添加时后端说到了上限（别处刚加过）：对话框里说明原因", async () => {
    const { api, memories } = await openMemories({ memoryLimit: 1 });
    api.on("POST", memoriesPath, () => jsonResponse(409, { error: { code: "memory_limit_reached", message: "记忆已到上限" }, request_id: "fake-request" }));
    await userEvent.click(await memories.findByRole("button", { name: "添加记忆" }));
    const dialog = within(screen.getByRole("dialog", { name: "添加记忆" }));
    await userEvent.type(dialog.getByRole("textbox", { name: "内容" }), "新的一条");
    await userEvent.click(dialog.getByRole("button", { name: "保存" }));
    expect(await dialog.findByText("最多 1 条记忆。请先删除不需要的记忆。")).toBeTruthy();
  });

  it("成员开关关闭时成员仍能查看与删除，不能添加与修改", async () => {
    const { api, memories } = await openMemories({ role: "user", disabled: true, memories: [memory(1, "回答都用繁体")] });
    expect(await memories.findByText("回答都用繁体")).toBeTruthy();
    expect(memories.getByText("管理员暂时关闭了成员使用管家，记忆只能查看和删除。")).toBeTruthy();
    expect((memories.getByRole("button", { name: "添加记忆" }) as HTMLButtonElement).disabled).toBe(true);
    expect(memories.queryByRole("button", { name: "修改…" })).toBeNull();
    await userEvent.click(memories.getByRole("button", { name: "删除…" }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "删除此记忆？" })).getByRole("button", { name: "删除" }));
    await waitFor(() => expect(api.requestsTo("DELETE", `${memoriesPath}/${memory(1, "").id}`)).toHaveLength(1));
    expect(await memories.findByText("还没有记忆")).toBeTruthy();
  });
});

describe("设置 › Agent › MCP与访问（管理员的成员部分）", () => {
  it("关掉成员开关立即提交；添加与移除可连接的内网地址", async () => {
    const { api } = await openAgent({ tab: "access" });
    const members = await findGroup("成员");
    const toggle = await members.findByRole("switch", { name: "允许普通成员使用 Agent" });
    expect((toggle as HTMLInputElement).checked).toBe(true);
    await userEvent.click(toggle);
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/steward/settings").map((request) => request.body)).toEqual([{ members_enabled: false }]));
    await waitFor(() => expect((members.getByRole("switch", { name: "允许普通成员使用 Agent" }) as HTMLInputElement).checked).toBe(false));
    // 关掉之后没有内网地址这一行。
    expect(members.queryByRole("button", { name: "添加地址" })).toBeNull();
    await userEvent.click(members.getByRole("switch", { name: "允许普通成员使用 Agent" }));
    await waitFor(() => expect((members.getByRole("switch", { name: "允许普通成员使用 Agent" }) as HTMLInputElement).checked).toBe(true));

    expect(await members.findByText("可连接的内网地址")).toBeTruthy();
    expect(members.queryByRole("list", { name: "可连接的内网地址" })).toBeNull();
    await userEvent.click(members.getByRole("button", { name: "添加地址" }));
    const dialog = within(screen.getByRole("dialog", { name: "添加成员可以连接的地址" }));
    await userEvent.type(dialog.getByLabelText("主机"), "192.168.1.20:11434");
    await userEvent.type(dialog.getByLabelText("端口"), "11434");
    await userEvent.click(dialog.getByRole("button", { name: "添加" }));
    expect(dialog.getByText("填写主机名或 IP，不带端口和方括号，例如 192.168.1.20。")).toBeTruthy();
    await userEvent.clear(dialog.getByLabelText("主机"));
    await userEvent.type(dialog.getByLabelText("主机"), "192.168.1.20");
    await userEvent.click(dialog.getByRole("button", { name: "添加" }));
    await waitFor(() => expect(api.requestsTo("POST", "/api/v1/admin/steward/egress-allowlist").map((request) => request.body)).toEqual([{ host: "192.168.1.20", port: 11434 }]));
    const list = within(await members.findByRole("list", { name: "可连接的内网地址" }));
    expect(list.getByText("192.168.1.20:11434")).toBeTruthy();

    await userEvent.click(list.getByRole("button", { name: "移除 192.168.1.20:11434" }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "移除 192.168.1.20:11434？" })).getByRole("button", { name: "移除" }));
    await waitFor(() => expect(api.requestsTo("DELETE", "/api/v1/admin/steward/egress-allowlist").map((request) => request.body)).toEqual([{ host: "192.168.1.20", port: 11434 }]));
    await waitFor(() => expect(members.queryByRole("list", { name: "可连接的内网地址" })).toBeNull());
  });
});
