import { act, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { sampleBody } from "../../../test/api-samples";
import { storedMessage } from "../../../test/fake-steward";
import { decodeConversationDetail } from "../api/decoders";
import { threadOf } from "../hooks/use-run";
import { emptyRunView } from "../run/reduce";
import type { ActiveRun, RunSnapshot } from "../run/run-store";
import { playbackZoneOf, Thread } from "./thread";

afterEach(() => {
  vi.useRealTimers();
});

it("只为成功的提问渲染卡片，用紧接的用户回合标记答案", () => {
  const detail = decodeConversationDetail(sampleBody("steward/conversation-question"));
  const assistant = detail.messages.find((message) => message.role === "assistant");
  const call = assistant?.tool_calls[0];
  if (assistant === undefined || call === undefined) throw new Error("缺少提问样本");
  const messages = detail.messages.map((message) => message.id !== assistant.id ? message : {
    ...message,
    tool_calls: [...message.tool_calls, {
      ...call,
      id: "00000000-0000-4000-8000-000000000099",
      input: { question: "失败的提问", options: [{ label: "一" }, { label: "二" }] },
      status: "failed" as const,
      error_code: "invalid_input",
    }],
  });
  const snapshot: RunSnapshot = { runs: new Map(), ends: new Map(), detached: new Map() };
  const onAnswer = vi.fn();
  const onContinue = vi.fn();
  const { rerender } = render(<Thread view={threadOf({ ...detail, messages }, snapshot, detail.id)} busy={false} onContinue={onContinue} onAnswer={onAnswer} />);
  const card = within(screen.getByRole("region", { name: "管家的提问" }));
  expect(card.getByRole("heading", { name: /年份/ })).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "失败的提问" })).toBeNull();
  const button = card.getByRole("button", { name: /首发年份/ });
  expect(button).toHaveProperty("disabled", false);

  const answered = decodeConversationDetail({
    ...detail,
    messages: [...messages, storedMessage(4, "user", [{ type: "text", text: "首发年份" }]), storedMessage(5, "user", [{ type: "text", text: "当前版本年份" }])],
  });
  rerender(<Thread view={threadOf(answered, snapshot, detail.id)} busy={false} onContinue={onContinue} onAnswer={onAnswer} />);
  expect(card.getByRole("button", { name: /首发年份/, pressed: true })).toHaveProperty("disabled", true);
  expect(card.getByRole("button", { name: /当前版本年份/, pressed: false })).toHaveProperty("disabled", true);
});

it("运行持续重连两秒后显示读屏提示，接回后立即清除", () => {
  vi.useFakeTimers();
  const run: ActiveRun = {
    conversationId: "conversation",
    userText: "帮我查一下",
    baseSequence: 0,
    view: emptyRunView,
    phase: "running",
    lastSeq: 0,
    reconnecting: false,
  };
  const onContinue = vi.fn();
  const renderThread = (reconnecting: boolean) => {
    const snapshot: RunSnapshot = {
      runs: new Map([[run.conversationId, { ...run, reconnecting }]]),
      ends: new Map(),
      detached: new Map(),
    };
    return <Thread view={threadOf(undefined, snapshot, run.conversationId)} busy onContinue={onContinue} />;
  };
  const { rerender } = render(renderThread(false));
  expect(screen.queryByRole("status")).toBeNull();

  rerender(renderThread(true));
  act(() => vi.advanceTimersByTime(1_999));
  expect(screen.queryByText("连接断了，正在接回")).toBeNull();
  act(() => vi.advanceTimersByTime(1));
  expect(screen.getByRole("status").textContent).toBe("连接断了，正在接回");

  rerender(renderThread(false));
  expect(screen.queryByRole("status")).toBeNull();
});

it("待并入的插话排在最后，带“待并入”标记；撤回键交给调用方，撤回中停用", () => {
  const detail = decodeConversationDetail(sampleBody("steward/conversation"));
  const queuedId = "00000000-0000-4000-8000-0000000000a1";
  const run: ActiveRun = {
    conversationId: detail.id,
    userText: "找贝九",
    baseSequence: detail.messages.at(-1)?.sequence ?? 0,
    view: { ...emptyRunView, queued: [{ id: queuedId, text: "只看黑胶" }] },
    phase: "running",
    lastSeq: 0,
    reconnecting: false,
  };
  const snapshot: RunSnapshot = { runs: new Map([[detail.id, run]]), ends: new Map(), detached: new Map() };
  const onWithdraw = vi.fn();
  const view = threadOf(detail, snapshot, detail.id);
  const { rerender } = render(<Thread view={view} busy onContinue={() => undefined} onWithdraw={onWithdraw} />);
  expect(screen.getByText("只看黑胶")).toBeTruthy();
  expect(screen.getByRole("img", { name: "待并入" })).toBeTruthy();
  screen.getByRole("button", { name: "撤回" }).click();
  expect(onWithdraw).toHaveBeenCalledWith(queuedId);
  rerender(<Thread view={view} busy onContinue={() => undefined} onWithdraw={onWithdraw} withdrawing={new Set([queuedId])} />);
  expect(screen.getByRole("button", { name: "撤回" })).toHaveProperty("disabled", true);
});

it("播放控制卡的播放区：回合里最后一次成功的播放类调用（转移播放取目标），没有写播放区时是 null，没有这类调用时不显示", () => {
  const item = (name: string, input: unknown, status: "succeeded" | "failed" = "succeeded") => ({ callId: name, name, input, status, output: null, errorCode: null, durationMs: null, executed: true, textsBefore: 0 });
  expect(playbackZoneOf([item("list_albums", {})])).toBeNull();
  expect(playbackZoneOf([item("play_tracks", { zone_id: "zone-a" }, "failed")])).toBeNull();
  expect(playbackZoneOf([item("play_tracks", { zone_id: "zone-a" }), item("control_playback", { action: "pause" })])).toEqual({ zoneId: null });
  expect(playbackZoneOf([item("play_tracks", { zone_id: "zone-a" }), item("transfer_playback", { zone_id: "zone-a", target_zone_id: "zone-b" })])).toEqual({ zoneId: "zone-b" });
});
