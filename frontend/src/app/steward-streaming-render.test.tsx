import { renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createElement } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useThread } from "../features/steward/hooks/use-run";
import { getRunSnapshot } from "../features/steward/run/run-store";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { conversationOf, installStewardApi, settingsOf, storedMessage } from "../test/fake-steward";
import { renderApp } from "../test/render-app";

// 记下每段 Markdown 被解析（渲染）的次数：按正文计数。
const parses = vi.hoisted(() => new Map<string, number>());
vi.mock("react-markdown", async (original) => {
  const actual = await original<typeof import("react-markdown")>();
  const Real = actual.default;
  function CountingMarkdown(props: Parameters<typeof Real>[0]) {
    const key = String(props.children);
    parses.set(key, (parses.get(key) ?? 0) + 1);
    return createElement(Real, props);
  }
  return { ...actual, default: CountingMarkdown };
});

const id = "00000000-0000-4000-8000-000000000001";
const other = "00000000-0000-4000-8000-000000000002";

function setup() {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  installOverviewApi(api);
  return installStewardApi(api, {
    settings: settingsOf({ display_name: "小蓝" }),
    conversations: [
      conversationOf(id, { title: "第一段对话", messages: [storedMessage(1, "user", [{ type: "text", text: "上一个问题" }]), storedMessage(2, "assistant", [{ type: "text", text: "上一个回答" }], [], "2026-11-16T00:00:05Z")] }),
      conversationOf(other, { title: "第二段对话" }),
    ],
  });
}

const parsed = (text: string) => parses.get(text) ?? 0;

afterEach(() => {
  parses.clear();
  vi.unstubAllGlobals();
});

describe("管家对话的流式渲染（F5）", () => {
  it("流式事件只重新解析正在生成的那段，已完成回合的回答不再解析", async () => {
    const state = setup();
    renderApp({ path: `/steward/${id}` });
    const conversation = within(await screen.findByRole("region", { name: "对话" }));
    expect(await conversation.findByText("上一个回答")).toBeTruthy();
    await userEvent.type(conversation.getByRole("textbox", { name: "回复小蓝" }), "再问一次{Enter}");
    await waitFor(() => expect(state.runs).toHaveLength(1));
    const stream = state.runs[0]?.stream;
    if (stream === undefined) throw new Error("没有开始运行");
    stream.send("text", { type: "text", step: 1, text: "第一段" });
    expect(await conversation.findByText("第一段")).toBeTruthy();
    const settled = parsed("上一个回答");
    expect(settled).toBeGreaterThan(0);

    for (const [delta, shown] of [["，第二段", "第一段，第二段"], ["，第三段", "第一段，第二段，第三段"], ["。", "第一段，第二段，第三段。"]] as const) {
      stream.send("text", { type: "text", step: 1, text: delta });
      expect(await conversation.findByText(shown)).toBeTruthy();
    }
    expect(parsed("第一段，第二段，第三段。")).toBeGreaterThan(0);
    expect(parsed("上一个回答")).toBe(settled);
  });

  it("只订阅当前会话的运行：别的会话的流式事件不让当前对话重绘", async () => {
    const state = setup();
    const { history } = renderApp({ path: `/steward/${other}` });
    const second = within(await screen.findByRole("region", { name: "对话" }));
    await userEvent.type(await second.findByRole("textbox", { name: /小蓝$/ }), "后台慢慢查{Enter}");
    await waitFor(() => expect(state.runs).toHaveLength(1));
    const stream = state.runs[0]?.stream;
    if (stream === undefined) throw new Error("没有开始运行");

    await history.push(`/steward/${id}`);
    const first = within(await screen.findByRole("region", { name: "对话" }));
    expect(await first.findByText("上一个回答")).toBeTruthy();
    expect(getRunSnapshot().runs.has(other)).toBe(true);
    const shown = parsed("上一个回答");
    // 同一个 store 上再挂一个只看第一段对话的 useThread，数它的渲染次数。
    let renders = 0;
    const detail = { id, title: "第一段对话", mode: "assistant" as const, model: "", status: "idle" as const, created_at: "2026-11-16T00:00:00Z", updated_at: "2026-11-16T00:00:05Z", last_run_finished_at: null, messages: [], pending_plan: null };
    const probe = renderHook(() => {
      renders += 1;
      return useThread(id, detail);
    });
    const initial = renders;

    for (const text of ["一", "二", "三"]) stream.send("text", { type: "text", step: 1, text });
    await waitFor(() => expect(getRunSnapshot().runs.get(other)?.view.texts.join("")).toBe("一二三"));
    expect(renders).toBe(initial);
    expect(probe.result.current.live).toBe(false);
    expect(parsed("上一个回答")).toBe(shown);
  });
});
