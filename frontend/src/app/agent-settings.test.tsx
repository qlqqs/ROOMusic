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

/** 没有配置过的设置（样本 settings-empty）。 */
const emptySettings = () => settingsOf({ endpoint: "", key_last_four: "", key_saved: false, model: "", protocol: "", probe_result: null, probed_at: null, display_name: "", updated_at: null });

function setup(options: { role?: "admin" | "user" } & Partial<StewardFake> = {}) {
  const { role = "admin", ...steward } = options;
  const api = installFakeApi();
  installFakeSession(api, { current: role === "admin" ? "curator" : "listener" });
  installOverviewApi(api);
  api.on("GET", "/api/v1/me/steward/tokens", () => sampleResponse("steward/tokens/list"));
  const state = installStewardApi(api, steward);
  return { api, state };
}

async function openAgent(options: Parameters<typeof setup>[0] = {}) {
  const context = setup(options);
  const view = renderApp({ path: "/settings/agent" });
  await screen.findByRole("heading", { level: 1, name: "Agent" });
  return { ...context, ...view };
}

const group = (name: string) => within(screen.getByRole("region", { name }));

afterEach(() => setDockOpen(false));

describe("设置 › Agent › 名称", () => {
  it("改名只提交 display_name；顶栏按钮、面板标题与输入框提示不刷新就变成新名字", async () => {
    const { api } = await openAgent({ settings: settingsOf({ display_name: "" }) });
    expect(await screen.findByRole("button", { name: "管家" })).toBeTruthy();
    const name = await screen.findByRole("textbox", { name: "名称" });
    await userEvent.type(name, "  小蓝 ");
    await userEvent.click(group("名称").getByRole("button", { name: "保存" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ display_name: "小蓝" }]));
    const entry = await screen.findByRole("button", { name: "小蓝" });
    expect(group("名称").getByText("已保存")).toBeTruthy();

    await userEvent.click(entry);
    await vi.dynamicImportSettled();
    const panel = within(await screen.findByRole("complementary", { name: "小蓝" }));
    expect(panel.getByRole("heading", { level: 2, name: /小蓝\s*新对话/ })).toBeTruthy();
    expect(panel.getByRole("button", { name: "小蓝：新对话，切换对话" })).toBeTruthy();
    expect(await panel.findByRole("textbox", { name: "询问小蓝" })).toBeTruthy();
  });

  it("恢复为“管家”提交空名字；超过 20 个字不能保存", async () => {
    const { api } = await openAgent({ settings: settingsOf({ display_name: "小蓝" }) });
    const name = await screen.findByRole("textbox", { name: "名称" });
    await userEvent.clear(name);
    await userEvent.type(name, "一二三四五六七八九十一二三四五六七八九十一");
    expect(screen.getByText("最多 20 个字。")).toBeTruthy();
    expect((group("名称").getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
    await userEvent.click(group("名称").getByRole("button", { name: "恢复为“管家”" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ display_name: "" }]));
    expect(await screen.findByRole("button", { name: "管家" })).toBeTruthy();
  });
});

it("在模式组选择 Steward 只提交默认模式", async () => {
  const { api } = await openAgent({ settings: settingsOf({ default_mode: "assistant" }) });
  const modes = within(await screen.findByRole("region", { name: "模式" }));
  await userEvent.click(modes.getByRole("radio", { name: "Steward" }));
  await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ default_mode: "steward" }]));
});

it("思考强度在模型组里，默认“中”；选“高”只提交思考强度", async () => {
  const { api } = await openAgent({ settings: settingsOf({ reasoning_effort: "medium" }) });
  const model = within(await screen.findByRole("region", { name: "模型" }));
  const efforts = model.getByRole("radiogroup", { name: "思考强度" });
  expect((within(efforts).getByRole("radio", { name: "中" }) as HTMLInputElement).checked).toBe(true);
  expect(model.queryByText(/当前模型不支持，此设置不生效/)).toBeNull();
  await userEvent.click(within(efforts).getByRole("radio", { name: "高" }));
  await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ reasoning_effort: "high" }]));
});

it("检测确认模型不支持思考强度：设置说明与检测结果都注明已忽略", async () => {
  const probe = (settingsOf().probe_result ?? {}) as Record<string, unknown>;
  await openAgent({ settings: settingsOf({ reasoning_effort: "high", probe_result: { ...probe, reasoning_effort: "unsupported" } }) });
  const model = within(await screen.findByRole("region", { name: "模型" }));
  expect(model.getByText(/当前模型不支持，此设置不生效。$/)).toBeTruthy();
  expect(within(model.getByRole("region", { name: "检测结果" })).getByText("不支持，已忽略")).toBeTruthy();
});

describe("设置 › Agent › 检测结果的上下文长度", () => {
  const probe = (settingsOf().probe_result ?? {}) as { models: { id: string; context_length?: number }[] };
  const model = settingsOf()["model"] as string;
  const withContext = (length: number | undefined) =>
    settingsOf({ required_context: 36864, probe_result: { ...probe, models: probe.models.map((item) => (item.id === model ? { id: item.id, ...(length === undefined ? {} : { context_length: length }) } : item)) } });
  const probeResult = async () => within(await screen.findByRole("region", { name: "检测结果" }));

  it("比管家第一轮所需的小时标出并提示需要多少", async () => {
    await openAgent({ settings: withContext(32768) });
    const result = await probeResult();
    expect(result.getByText("32,768 token")).toBeTruthy();
    expect(result.getByText("管家至少需要约 36,864 token 的上下文。请调大模型服务的上下文长度，或换用上下文更大的模型。")).toBeTruthy();
  });

  it("够用时只显示长度，不提示", async () => {
    await openAgent({ settings: withContext(131072) });
    const result = await probeResult();
    expect(result.getByText("131,072 token")).toBeTruthy();
    expect(result.queryByText(/管家至少需要/)).toBeNull();
  });

  it("端点没有报告长度时写“未报告”，并说明管家需要多少", async () => {
    await openAgent({ settings: withContext(undefined) });
    const result = await probeResult();
    expect(result.getByText("上下文长度")).toBeTruthy();
    expect(result.getByText("未报告")).toBeTruthy();
    expect(result.getByText("管家需要约 36,864 token 的上下文。模型服务没有报告上下文长度，请确认它加载的上下文不小于这个值。")).toBeTruthy();
    expect(result.queryByText(/管家至少需要/)).toBeNull();
  });

  it("端点没有报告长度、也没有所需上下文时不显示这一行", async () => {
    const settings = withContext(undefined);
    delete settings["required_context"];
    await openAgent({ settings });
    expect((await probeResult()).queryByText("上下文长度")).toBeNull();
  });
});

describe("设置 › Agent › 联网搜索（C8）", () => {
  const searchTestPath = "/api/v1/me/steward/settings/search-test";
  const source = (name: RegExp) => group("联网搜索").getByRole("radio", { name });
  const openSearch = async (options: Parameters<typeof setup>[0] = {}) => {
    const context = await openAgent(options);
    await screen.findByRole("region", { name: "联网搜索" });
    return context;
  };

  it("选 SearXNG 填地址保存，只提交来源与地址；保存后测试搜索显示结果数", async () => {
    const { api } = await openSearch();
    const test = await group("联网搜索").findByRole("button", { name: "测试搜索" });
    expect((test as HTMLButtonElement).disabled).toBe(true);
    expect((source(/^不使用联网搜索/) as HTMLInputElement).checked).toBe(true);
    await userEvent.click(source(/^自行部署的 SearXNG/));
    await userEvent.type(screen.getByLabelText("SearXNG 地址"), " http://192.168.1.30:8888 ");
    expect(group("联网搜索").getByText("保存后才能测试。")).toBeTruthy();
    await userEvent.click(group("联网搜索").getByRole("button", { name: "保存" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ search_source: "searxng", searxng_url: "http://192.168.1.30:8888" }]));
    expect(await group("联网搜索").findByText("已保存")).toBeTruthy();
    await waitFor(() => expect((test as HTMLButtonElement).disabled).toBe(false));
    await userEvent.click(test);
    expect(await screen.findByText("本次搜索到 3 条结果。")).toBeTruthy();
    expect(api.requestsTo("POST", searchTestPath).map((request) => request.body ?? null)).toEqual([null]);
  });

  it("测试没有通过时说明原因：SearXNG 没有开启 JSON、Tavily 额度用完", async () => {
    const { state } = await openSearch({ settings: settingsOf({ search_source: "searxng", searxng_url: "http://192.168.1.30:8888" }) });
    state.searchTestResult = { ok: false, code: "searxng_json_disabled" };
    await userEvent.click(await group("联网搜索").findByRole("button", { name: "测试搜索" }));
    expect(await screen.findByText(/此实例未启用 JSON 输出/)).toBeTruthy();
    state.searchTestResult = { ok: false, code: "search_quota_exceeded" };
    await userEvent.click(group("联网搜索").getByRole("button", { name: "测试搜索" }));
    expect(await screen.findByText("搜索服务额度已用完，或超出了套餐限制。")).toBeTruthy();
  });

  it("Tavily 密钥：保存时作为 search_key 提交，之后只显示末四位，不留在页面与 mutation 缓存里；可以清除", async () => {
    const { api, runtime } = await openSearch();
    await userEvent.click(await group("联网搜索").findByRole("radio", { name: /^Tavily/ }));
    const save = group("联网搜索").getByRole("button", { name: "保存" }) as HTMLButtonElement;
    // 没有密钥时不能保存。
    expect(save.disabled).toBe(true);
    await userEvent.type(screen.getByLabelText("Tavily 密钥"), "tvly-synthetic-secret");
    await userEvent.click(save);
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ search_source: "tavily", search_key: "tvly-synthetic-secret" }]));
    expect(await group("联网搜索").findByText("已保存，末四位 cret")).toBeTruthy();
    expect(screen.queryByDisplayValue("tvly-synthetic-secret")).toBeNull();
    expect(JSON.stringify(runtime.queryClient.getMutationCache().getAll().map((mutation) => mutation.state.variables))).not.toContain("tvly-synthetic-secret");
    await userEvent.click(group("联网搜索").getByRole("button", { name: "清除 Tavily 密钥" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body).at(-1)).toEqual({ search_key: null }));
    expect(await screen.findByLabelText("Tavily 密钥")).toBeTruthy();
  });

  it("Tavily 密钥解不开：提示重新填写，可以清除", async () => {
    const { api } = await openSearch({ settings: settingsOf({ search_source: "tavily", search_key_saved: true, search_key_last_four: "abcd", search_key_needs_reentry: true }) });
    expect(await group("联网搜索").findByText("需要重新填写 Tavily 密钥")).toBeTruthy();
    expect((screen.getByLabelText("Tavily 密钥") as HTMLInputElement).type).toBe("password");
    await userEvent.click(group("联网搜索").getByRole("button", { name: "清除 Tavily 密钥" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ search_key: null }]));
  });

  it("模型自带：检测没有确认支持时不能选并说明去哪里改；在检测结果里改成支持之后可以选", async () => {
    const { api } = await openSearch();
    const native = source(/^模型自带搜索/) as HTMLInputElement;
    expect(native.disabled).toBe(true);
    expect(group("联网搜索").getByText(/检测未能确认此模型支持/)).toBeTruthy();
    const result = within(screen.getByRole("region", { name: "检测结果" }));
    expect(result.getByText("自带搜索")).toBeTruthy();
    await userEvent.click(result.getByRole("button", { name: "修改自带搜索" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "支持" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ overrides: { native_search: "supported" } }]));
    await waitFor(() => expect((source(/^模型自带搜索/) as HTMLInputElement).disabled).toBe(false));
    await userEvent.click(source(/^模型自带搜索/));
    await userEvent.click(group("联网搜索").getByRole("button", { name: "保存" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body).at(-1)).toEqual({ search_source: "native" }));
    // 自带搜索不用测试：测试按钮停用。
    expect((group("联网搜索").getByRole("button", { name: "测试搜索" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("检测确认不支持时说明检测的结论", async () => {
    await openSearch({ settings: settingsOf({ probe_result: { models: [], protocol: "messages", tool_support: "supported", native_search: "unsupported" } }) });
    expect(await group("联网搜索").findByText(/检测结果显示此模型不支持/)).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "检测结果" })).getByText("不支持")).toBeTruthy();
  });

  it("成员的 SearXNG 地址被出站策略拒绝：沿用模型端点的说明，提示管理员放行", async () => {
    const { api } = await openSearch({ role: "user" });
    api.on("PUT", settingsPath, () => sampleResponse("steward/egress-denied-settings"));
    await userEvent.click(await group("联网搜索").findByRole("radio", { name: /^自行部署的 SearXNG/ }));
    await userEvent.type(screen.getByLabelText("SearXNG 地址"), "http://192.168.1.30:8888");
    await userEvent.click(group("联网搜索").getByRole("button", { name: "保存" }));
    expect(await screen.findByText(/成员的 SearXNG 地址只能使用公网地址/)).toBeTruthy();
    expect(screen.getByText("无法保存联网搜索设置")).toBeTruthy();
  });
});

describe("设置 › Agent › 模型", () => {
  it("未配置时在这一栏填地址、密钥与模型，检测通过后可以直接开始对话；密钥不留在页面、浏览器存储与 mutation 缓存里", async () => {
    const { api, history, runtime } = await openAgent({ settings: emptySettings() });
    await userEvent.type(await screen.findByLabelText("接口地址"), "http://127.0.0.1:12345");
    await userEvent.type(screen.getByLabelText("密钥"), "sk-synthetic-secret");
    await userEvent.type(screen.getByLabelText("对话模型"), "synthetic-model");
    await userEvent.click(screen.getByRole("button", { name: "检测" }));
    await waitFor(() => expect(api.requestsTo("POST", probePath).map((request) => request.body)).toEqual([{ endpoint: "http://127.0.0.1:12345", key: "sk-synthetic-secret", model: "synthetic-model" }]));
    expect(await screen.findByText("已保存，末四位 cret")).toBeTruthy();
    expect(screen.queryByDisplayValue("sk-synthetic-secret")).toBeNull();
    for (const storage of [window.localStorage, window.sessionStorage]) {
      for (let index = 0; index < storage.length; index += 1) expect(storage.getItem(storage.key(index) ?? "")).not.toContain("sk-synthetic-secret");
    }
    expect(JSON.stringify(runtime.queryClient.getMutationCache().getAll().map((mutation) => mutation.state.variables))).not.toContain("sk-synthetic-secret");
    const result = within(screen.getByRole("region", { name: "检测结果" }));
    expect(result.getByText("OpenAI 兼容接口")).toBeTruthy();
    expect(result.getByText("支持")).toBeTruthy();

    history.push("/steward");
    expect(await screen.findByRole("textbox", { name: "询问管家" })).toBeTruthy();
  });

  it("面板里的“前往设置”到达这一栏", async () => {
    setup({ settings: emptySettings() });
    const { history } = renderApp({ path: "/" });
    await screen.findByRole("heading", { level: 1, name: "概览" });
    await userEvent.click(await screen.findByRole("button", { name: "管家" }));
    await userEvent.click(within(await screen.findByRole("complementary", { name: "管家" })).getByRole("link", { name: "前往设置" }));
    await waitFor(() => expect(history.location.pathname).toBe("/settings/agent"));
    expect(await screen.findByRole("heading", { level: 1, name: "Agent" })).toBeTruthy();
  });

  it("检测失败：逐条显示每一步的原因，原设置不变", async () => {
    const { api, state } = await openAgent({ settings: settingsOf({ display_name: "", probe_result: null, probed_at: null }) });
    state.probeResponse = sampleResponse("steward/provider-unreachable");
    await userEvent.click(await screen.findByRole("button", { name: "检测" }));
    expect(await screen.findByText("检测未通过，原设置保持不变")).toBeTruthy();
    expect(screen.getByText("无法通过模型服务认证。请检查密钥。")).toBeTruthy();
    const result = within(screen.getByRole("region", { name: "检测结果" }));
    expect(result.getByText("本次检测结果（未保存）")).toBeTruthy();
    expect(result.getByRole("list", { name: "未通过的步骤" }).textContent).toBe(
      "检查 Responses 接口（OpenAI Responses 接口）：认证失败，请检查密钥，接口返回 401：[已隐藏]测试工具调用（OpenAI 兼容接口）：认证失败，请检查密钥，接口返回 401：[已隐藏]测试思考强度（OpenAI 兼容接口）：认证失败，请检查密钥，接口返回 401：[已隐藏]",
    );
    expect(result.queryByRole("button", { name: "修改调用工具" })).toBeNull();
    // 原设置不变：地址与已存密钥一行照旧。
    expect((screen.getByLabelText("接口地址") as HTMLInputElement).value).toBe("http://127.0.0.1:12345");
    expect(screen.getByText("已保存，末四位 -key")).toBeTruthy();
    expect(api.requestsTo("PUT", settingsPath)).toHaveLength(0);
  });

  it("检测失败的步骤不认识时写“其他检查”，原因照常显示", async () => {
    const { state } = await openAgent();
    state.probeResponse = jsonResponse(503, withValue(sampleBody("steward/provider-unreachable"), ["probe_result", "failures", 0, "step"], "brand_new_step"));
    await userEvent.click(await screen.findByRole("button", { name: "检测" }));
    expect(await screen.findByText("检测未通过，原设置保持不变")).toBeTruthy();
    expect(screen.getByRole("list", { name: "未通过的步骤" }).textContent).toMatch(/^其他检查（OpenAI Responses 接口）：认证失败，请检查密钥/);
  });

  it("地址被出站策略拒绝：说明成员只能用公网地址、需要管理员放行", async () => {
    const { state } = await openAgent({ role: "user" });
    state.probeResponse = sampleResponse("steward/egress-denied");
    await userEvent.click(await screen.findByRole("button", { name: "检测" }));
    expect(await screen.findByText(/成员的模型接口只能使用公网地址/)).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "检测结果" })).getByText(/检查接口地址：地址不允许连接/)).toBeTruthy();
  });

  it("模型不支持调用工具：按原型显示；“修改”写 overrides", async () => {
    const { api } = await openAgent({ settings: settingsOf(sampleBody("steward/probe-unsupported") as Record<string, unknown>) });
    const result = within(await screen.findByRole("region", { name: "检测结果" }));
    expect(result.getByText("此模型不支持")).toBeTruthy();
    expect(result.getByText("管家需要调用工具才能查询曲库。请更换支持工具调用的模型；如果确定当前模型支持，请点击“修改”。")).toBeTruthy();
    await userEvent.click(result.getByRole("button", { name: "修改调用工具" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "支持" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ overrides: { tool_support: "supported" } }]));
    const updated = within(await screen.findByRole("region", { name: "检测结果" }));
    expect(await updated.findByText("手动修改")).toBeTruthy();
    expect(updated.getByText("支持")).toBeTruthy();
  });

  it("对话模型从检测到的模型里选或直接填写，保存只提交 model", async () => {
    const { api } = await openAgent({ settings: settingsOf({ probe_result: { models: [{ id: "synthetic-model" }, { id: "bigger-model" }], protocol: "openai", tool_support: "supported" } }) });
    const input = await screen.findByLabelText("对话模型");
    expect(Array.from(document.querySelectorAll(`#${CSS.escape(input.getAttribute("list") ?? "")} option`)).map((option) => (option as HTMLOptionElement).value)).toEqual(["synthetic-model", "bigger-model"]);
    await userEvent.clear(input);
    await userEvent.type(input, "bigger-model");
    await userEvent.click(within(input.closest("form") as HTMLElement).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ model: "bigger-model" }]));
  });

  it("审查模型（C7）：留空表示与对话模型相同；从检测到的模型里选，保存只提交 review_model，清空后保存空字符串", async () => {
    const { api } = await openAgent({ settings: settingsOf({ review_model: "", probe_result: { models: [{ id: "synthetic-model" }, { id: "bigger-model" }], protocol: "openai", tool_support: "supported" } }) });
    const input = await screen.findByLabelText("审查模型");
    expect((input as HTMLInputElement).value).toBe("");
    expect(input.getAttribute("placeholder")).toBe("与对话模型相同");
    expect(screen.getByText(/留空表示与对话模型相同；两者相同时审查的独立性有限/)).toBeTruthy();
    expect(Array.from(document.querySelectorAll(`#${CSS.escape(input.getAttribute("list") ?? "")} option`)).map((option) => (option as HTMLOptionElement).value)).toEqual(["synthetic-model", "bigger-model"]);
    const save = within(input.closest("form") as HTMLElement).getByRole("button", { name: "保存" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    await userEvent.type(input, "bigger-model");
    await userEvent.click(save);
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ review_model: "bigger-model" }]));
    await waitFor(() => expect(save.disabled).toBe(true));
    await userEvent.clear(input);
    await userEvent.click(save);
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ review_model: "bigger-model" }, { review_model: "" }]));
  });

  it("已存密钥只显示末四位，可以清除；清除后换成输入框，检测结论作废并提示重新检测", async () => {
    const { api } = await openAgent();
    expect(await screen.findByText("已保存，末四位 -key")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "清除模型密钥" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ key: null }]));
    expect(await screen.findByLabelText("密钥")).toBeTruthy();
    const result = within(screen.getByRole("region", { name: "检测结果" }));
    expect(result.getByText("还没有检测结果")).toBeTruthy();
    expect(result.getByText("OpenAI 兼容接口")).toBeTruthy();
    expect(result.getByText(/之前的检测结果已失效/)).toBeTruthy();
  });

  it("已存密钥解不开：提示重新填写，密钥换成输入框，也可以清除", async () => {
    const { api } = await openAgent({ settings: settingsOf({ key_needs_reentry: true }) });
    expect(await screen.findByText("需要重新填写密钥")).toBeTruthy();
    expect((screen.getByLabelText("密钥") as HTMLInputElement).type).toBe("password");
    await userEvent.click(screen.getByRole("button", { name: "清除模型密钥" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ key: null }]));
    await waitFor(() => expect(screen.queryByText("需要重新填写密钥")).toBeNull());
  });

  it("修改接口类型：检测结论被清掉后仍有“接口类型”一行，带手动修改标记、提示重新检测；可以改回检测结果", async () => {
    const { api } = await openAgent();
    await userEvent.click(within(await screen.findByRole("region", { name: "检测结果" })).getByRole("button", { name: "修改接口类型" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Anthropic Messages 接口" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ overrides: { protocol: "messages" } }]));
    const changed = within(await screen.findByRole("region", { name: "检测结果" }));
    expect(await changed.findByText("Anthropic Messages 接口")).toBeTruthy();
    expect(changed.getByText("手动修改")).toBeTruthy();
    expect(changed.getByText(/之前的检测结果已失效/)).toBeTruthy();
    expect(changed.queryByText("调用工具")).toBeNull();

    await userEvent.click(changed.getByRole("button", { name: "修改接口类型" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "改回检测结果" }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ overrides: { protocol: "messages" } }, { overrides: {} }]));
    const restored = within(await screen.findByRole("region", { name: "检测结果" }));
    expect(await restored.findByText("OpenAI 兼容接口")).toBeTruthy();
    expect(restored.queryByText("手动修改")).toBeNull();
  });

  it("接口类型可以手动选 Responses：检测没有确认时菜单与说明里提一句", async () => {
    const { api } = await openAgent({ settings: settingsOf({ probe_result: { models: [], protocol: "openai", tool_support: "supported", responses_available: false } }) });
    await userEvent.click(within(await screen.findByRole("region", { name: "检测结果" })).getByRole("button", { name: "修改接口类型" }));
    await userEvent.click(screen.getByRole("menuitem", { name: /OpenAI Responses 接口.*检测未确认此接口受支持/ }));
    await waitFor(() => expect(api.requestsTo("PUT", settingsPath).map((request) => request.body)).toEqual([{ overrides: { protocol: "responses" } }]));
    const changed = within(await screen.findByRole("region", { name: "检测结果" }));
    expect(await changed.findByText("OpenAI Responses 接口")).toBeTruthy();
    expect(changed.getByText(/Responses 接口为手动选择，检测未确认此接口受支持/)).toBeTruthy();
  });

  it("检测结论为 Responses 时直接显示这个接口，不带未确认的说明", async () => {
    await openAgent({ settings: settingsOf({ protocol: "responses", probe_result: { models: [], protocol: "responses", tool_support: "supported", responses_available: true } }) });
    const result = within(await screen.findByRole("region", { name: "检测结果" }));
    expect(await result.findByText("OpenAI Responses 接口")).toBeTruthy();
    expect(result.queryByText("手动修改")).toBeNull();
    expect(result.queryByText(/检测未确认此接口受支持/)).toBeNull();
    await userEvent.click(result.getByRole("button", { name: "修改接口类型" }));
    const item = screen.getByRole("menuitem", { name: /OpenAI Responses 接口/ });
    expect(item.textContent).toContain("当前");
    expect(item.textContent).not.toContain("检测未确认此接口受支持");
  });

  it("保存对话模型或清除密钥时，上一次失败检测的报告一起清掉", async () => {
    const { state } = await openAgent();
    state.probeResponse = sampleResponse("steward/provider-unreachable");
    await userEvent.click(await screen.findByRole("button", { name: "检测" }));
    expect(await screen.findByText("本次检测结果（未保存）")).toBeTruthy();
    const input = screen.getByLabelText("对话模型");
    await userEvent.clear(input);
    await userEvent.type(input, "bigger-model");
    await userEvent.click(within(input.closest("form") as HTMLElement).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByText("本次检测结果（未保存）")).toBeNull());

    state.probeResponse = sampleResponse("steward/provider-unreachable");
    await userEvent.click(screen.getByRole("button", { name: "检测" }));
    expect(await screen.findByText("本次检测结果（未保存）")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "清除模型密钥" }));
    await waitFor(() => expect(screen.queryByText("本次检测结果（未保存）")).toBeNull());
  });

  it("已存密钥时把地址换成别的主机：密钥换成输入框并说明要重新填写；留空检测不带密钥", async () => {
    const { api } = await openAgent();
    expect(await screen.findByText("已保存，末四位 -key")).toBeTruthy();
    const endpoint = screen.getByLabelText("接口地址");
    await userEvent.clear(endpoint);
    await userEvent.type(endpoint, "http://127.0.0.1:12346");
    expect(screen.queryByText("已保存，末四位 -key")).toBeNull();
    expect(screen.getByText("更换地址后需要重新填写密钥：原密钥只会发送到原地址。留空表示此地址不需要密钥。")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "检测" }));
    await waitFor(() => expect(api.requestsTo("POST", probePath).map((request) => request.body)).toEqual([{ endpoint: "http://127.0.0.1:12346", model: "synthetic-model" }]));
  });

  it("只改地址的路径（主机与端口不变）时，已存密钥一行不变", async () => {
    await openAgent();
    const endpoint = await screen.findByLabelText("接口地址");
    await userEvent.type(endpoint, "/v1");
    expect(screen.getByText("已保存，末四位 -key")).toBeTruthy();
  });

  it("检测进行中，改名保存、模型保存、清除与修改都先停用", async () => {
    const { api } = await openAgent({ settings: settingsOf({ display_name: "" }) });
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    api.on("POST", probePath, async () => {
      await held;
      return sampleResponse("steward/probe-supported");
    });
    await userEvent.type(await screen.findByRole("textbox", { name: "名称" }), "小蓝");
    await userEvent.click(screen.getByRole("button", { name: "检测" }));
    expect(await screen.findByRole("button", { name: "正在检测…" })).toBeTruthy();
    expect((group("名称").getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "清除模型密钥" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "修改接口类型" }) as HTMLButtonElement).disabled).toBe(true);
    release();
    await waitFor(() => expect((group("名称").getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false));
  });

  it("保存时得到 steward_disabled：设置重读，整栏切到说明", async () => {
    const { state } = await openAgent({ role: "user" });
    await userEvent.type(await screen.findByRole("textbox", { name: "名称" }), "小蓝");
    state.disabled = true;
    await userEvent.click(group("名称").getByRole("button", { name: "保存" }));
    expect(await screen.findByText("管理员已暂时停用此功能")).toBeTruthy();
    expect(screen.queryByLabelText("接口地址")).toBeNull();
  });
});

describe("设置 › Agent › 成员（管理员）", () => {
  it("关掉成员开关立即提交；添加与移除成员可以连接的内网地址", async () => {
    const { api } = await openAgent();
    const members = group("成员");
    const toggle = await members.findByRole("switch", { name: "允许普通成员使用 Agent" });
    expect((toggle as HTMLInputElement).checked).toBe(true);
    await userEvent.click(toggle);
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/steward/settings").map((request) => request.body)).toEqual([{ members_enabled: false }]));
    await waitFor(() => expect((members.getByRole("switch", { name: "允许普通成员使用 Agent" }) as HTMLInputElement).checked).toBe(false));

    const allowlist = group("成员可以连接的内网地址");
    expect(await allowlist.findByText("还没有添加地址。")).toBeTruthy();
    await userEvent.click(allowlist.getByRole("button", { name: "添加地址" }));
    const dialog = within(screen.getByRole("dialog", { name: "添加成员可以连接的地址" }));
    await userEvent.type(dialog.getByLabelText("主机"), "192.168.1.20:11434");
    await userEvent.type(dialog.getByLabelText("端口"), "11434");
    await userEvent.click(dialog.getByRole("button", { name: "添加" }));
    expect(dialog.getByText("填写主机名或 IP，不带端口和方括号，例如 192.168.1.20。")).toBeTruthy();
    await userEvent.clear(dialog.getByLabelText("主机"));
    await userEvent.type(dialog.getByLabelText("主机"), "192.168.1.20");
    await userEvent.click(dialog.getByRole("button", { name: "添加" }));
    await waitFor(() => expect(api.requestsTo("POST", "/api/v1/admin/steward/egress-allowlist").map((request) => request.body)).toEqual([{ host: "192.168.1.20", port: 11434 }]));
    expect(await allowlist.findByRole("rowheader", { name: "192.168.1.20" })).toBeTruthy();

    await userEvent.click(allowlist.getByRole("button", { name: "移除 192.168.1.20:11434" }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "移除 192.168.1.20:11434？" })).getByRole("button", { name: "移除" }));
    await waitFor(() => expect(api.requestsTo("DELETE", "/api/v1/admin/steward/egress-allowlist").map((request) => request.body)).toEqual([{ host: "192.168.1.20", port: 11434 }]));
    expect(await allowlist.findByText("还没有添加地址。")).toBeTruthy();
  });

  it("成员没有“成员”一段，不请求管理员接口", async () => {
    const { api } = await openAgent({ role: "user" });
    await screen.findByLabelText("接口地址");
    expect(screen.queryByRole("region", { name: "成员" })).toBeNull();
    expect(api.requestsTo("GET", "/api/v1/admin/steward/settings")).toHaveLength(0);
    expect(api.requestsTo("GET", "/api/v1/admin/steward/egress-allowlist")).toHaveLength(0);
  });

  it("成员开关关闭时成员只看到说明（访问令牌一组保留，仍能吊销）", async () => {
    await openAgent({ role: "user", disabled: true });
    expect(await screen.findByText("管理员已暂时停用此功能")).toBeTruthy();
    expect(screen.queryByLabelText("接口地址")).toBeNull();
    expect(screen.queryByRole("textbox", { name: "名称" })).toBeNull();
    expect(screen.getByRole("heading", { level: 2, name: "访问令牌" })).toBeTruthy();
  });

  it("各组依次是名字、模式、模型、管理员的整理模型、联网搜索、记忆、访问令牌与管理员的成员段", async () => {
    await openAgent();
    await screen.findByLabelText("接口地址");
    expect(screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent)).toEqual(["名称", "模式", "模型", "整理模型", "联网搜索", "记忆", "访问令牌", "成员", "成员可以连接的内网地址"]);
  });

  it("成员没有整理模型一组，也不读整理设置", async () => {
    const { api } = await openAgent({ role: "user" });
    await screen.findByLabelText("接口地址");
    expect(screen.queryByRole("heading", { level: 2, name: "整理模型" })).toBeNull();
    expect(api.requestsTo("GET", "/api/v1/admin/curation/settings")).toHaveLength(0);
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

  it("空状态说明记忆的来源、谁能看到与会发给模型；显示条数与字数的上限", async () => {
    await openAgent();
    const memories = group("记忆");
    expect(await memories.findByText("还没有记忆")).toBeTruthy();
    expect(memories.getByText(/在对话中按你的要求记下的，或你在此手动添加的偏好.*仅你本人可见，每次对话都会发送给你配置的模型/)).toBeTruthy();
    expect(memories.getByText(/共 0 条，最多 50 条；每条最多 500 个字/)).toBeTruthy();
    expect((memories.getByRole("button", { name: "全部清除…" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("添加：提交去掉首尾空白的内容，列表随之更新；超过字数上限不能保存", async () => {
    const { api } = await openAgent({ memoryMaxLength: 10 });
    const memories = group("记忆");
    await userEvent.click(await memories.findByRole("button", { name: "添加记忆" }));
    const dialog = within(screen.getByRole("dialog", { name: "添加记忆" }));
    const field = dialog.getByRole("textbox", { name: "内容" });
    expect(document.activeElement).toBe(field);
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
    expect(memories.getByText(/共 1 条/)).toBeTruthy();
  });

  it("修改与删除一条（删除前确认）；全部清除前确认", async () => {
    const { api, state } = await openAgent({ memories: [memory(1, "不喜欢现场录音版本"), memory(2, "回答都用繁体")] });
    const memories = group("记忆");
    const items = within(await memories.findByRole("list", { name: "记忆" }));
    // 按更新时间倒序。
    expect(items.getAllByRole("listitem").map((item) => item.querySelector("p")?.textContent)).toEqual(["回答都用繁体", "不喜欢现场录音版本"]);

    const first = within(items.getAllByRole("listitem")[0] as HTMLElement);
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

    await userEvent.click(memories.getByRole("button", { name: "全部清除…" }));
    const confirm = within(screen.getByRole("dialog", { name: "清除全部记忆？" }));
    expect(confirm.getByText(/1 条记忆都会删除，不能恢复/)).toBeTruthy();
    await userEvent.click(confirm.getByRole("button", { name: "全部清除" }));
    await waitFor(() => expect(api.requestsTo("DELETE", memoriesPath)).toHaveLength(1));
    expect(await memories.findByText("还没有记忆")).toBeTruthy();
    expect(state.memories).toEqual([]);
  });

  it("到了条数上限：不能添加，说明要先删掉不用的", async () => {
    await openAgent({ memories: [memory(1, "甲"), memory(2, "乙")], memoryLimit: 2 });
    const memories = group("记忆");
    expect(await memories.findByText("记忆已达上限（2 条）。请先删除不需要的记忆。")).toBeTruthy();
    expect((memories.getByRole("button", { name: "添加记忆" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("添加时后端说到了上限（别处刚加过）：对话框里说明原因", async () => {
    const { api } = await openAgent({ memoryLimit: 1 });
    api.on("POST", memoriesPath, () => jsonResponse(409, { error: { code: "memory_limit_reached", message: "记忆已到上限" }, request_id: "fake-request" }));
    await userEvent.click(await group("记忆").findByRole("button", { name: "添加记忆" }));
    const dialog = within(screen.getByRole("dialog", { name: "添加记忆" }));
    await userEvent.type(dialog.getByRole("textbox", { name: "内容" }), "新的一条");
    await userEvent.click(dialog.getByRole("button", { name: "保存" }));
    expect(await dialog.findByText("最多 1 条记忆。请先删除不需要的记忆。")).toBeTruthy();
  });

  it("成员开关关闭时成员仍能查看与删除，不能添加与修改", async () => {
    const { api } = await openAgent({ role: "user", disabled: true, memories: [memory(1, "回答都用繁体")] });
    const memories = group("记忆");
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
