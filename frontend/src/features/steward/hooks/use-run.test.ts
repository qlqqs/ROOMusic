import { describe, expect, it } from "vitest";
import type { ConversationDetailDTO, MessageDTO } from "../api/decoders";
import { applyRunEvent, emptyRunView, runBaseSequenceOf } from "../run/reduce";
import type { RunEvent } from "../api/decoders";
import type { ActiveRun, RunSnapshot } from "../run/run-store";
import { markViewing } from "../run/viewing";
import { answeredUnseen, threadOf } from "./use-run";

const id = "00000000-0000-4000-8000-000000000001";
const finished = "2026-11-16T00:00:10Z";

function message(sequence: number, role: MessageDTO["role"], text: string, createdAt: string): MessageDTO {
  return {
    id: `00000000-0000-4000-8000-${String(sequence).padStart(12, "0")}`,
    sequence,
    role,
    content: [{ type: "text", text }],
    input_tokens: null,
    output_tokens: null,
    created_at: createdAt,
    tool_calls: [],
  };
}

/** 刷新时会话还在运行：上一次运行（1、2）之后，这次运行的用户消息（3）与已经落库的第一步（4）。 */
const detail: ConversationDetailDTO = {
  id,
  title: "",
  mode: "assistant",
  model: "",
  status: "running",
  created_at: "2026-11-16T00:00:00Z",
  updated_at: "2026-11-16T00:00:20Z",
  last_run_finished_at: finished,
  messages: [
    message(1, "user", "上一个问题", "2026-11-16T00:00:01Z"),
    message(2, "assistant", "上一个回答", "2026-11-16T00:00:02Z"),
    message(3, "user", "这次的问题", "2026-11-16T00:00:11Z"),
    message(4, "assistant", "第一步说的话", "2026-11-16T00:00:12Z"),
  ],
  pending_plan: null,
};

function snapshotWith(run: Partial<ActiveRun>): RunSnapshot {
  const active: ActiveRun = { conversationId: id, userText: null, baseSequence: runBaseSequenceOf(detail), view: emptyRunView, phase: "running", lastSeq: 0, reconnecting: false, ...run };
  return { runs: new Map([[id, active]]), ends: new Map(), detached: new Map() };
}

describe("接回时的对话内容（C10）", () => {
  it("回放的内容并进这次的用户消息所在回合，已经落库的这次运行的部分不重复显示", () => {
    const view = threadOf(detail, snapshotWith({ view: { ...emptyRunView, texts: ["第一步说的话", "最终回答"], waiting: false } }), id);
    expect(view.turns.map((turn) => [turn.userText, turn.texts])).toEqual([
      ["上一个问题", ["上一个回答"]],
      ["这次的问题", ["第一步说的话", "最终回答"]],
    ]);
    expect(view.live).toBe(true);
  });

  it("较早的事件已经省略（history_gap）：显示全部落库内容，运行只给出进行中的状态", () => {
    const view = threadOf(detail, snapshotWith({ view: { ...emptyRunView, texts: ["", "后半段"], waiting: false, gap: true } }), id);
    expect(view.turns.map((turn) => turn.texts)).toEqual([["上一个回答"], ["第一步说的话"]]);
    expect(view.waiting).toBe(true);
  });

  it("摘要分界：取会话详情的 summary_through_message_id，运行里的 history_compacted 优先", () => {
    const idle = { ...detail, status: "idle" as const, summary_through_message_id: detail.messages[1]?.id ?? null };
    const empty: RunSnapshot = { runs: new Map(), ends: new Map(), detached: new Map() };
    const stored = threadOf(idle, empty, id);
    expect(stored.compactedAfter).toBe(stored.turns[0]?.key);
    expect(threadOf({ ...idle, summary_through_message_id: null }, empty, id).compactedAfter).toBeNull();
    const live = threadOf(detail, snapshotWith({ view: { ...emptyRunView, compactedThrough: detail.messages[3]?.id ?? null } }), id);
    expect(live.compactedAfter).toBe(detail.messages[2]?.id);
    const inTurn = threadOf(detail, snapshotWith({ userText: "接着核对", view: { ...emptyRunView, compactedThrough: message(8, "tool", "", finished).id } }), id);
    expect(inTurn.compactedAfter).toBe("live");
  });
});

describe("以工具结果收尾的会话", () => {
  it.each(["curation", "chat"] as const)("按会话类型 %s 判断是否需要继续", (kind) => {
    const finishedDetail: ConversationDetailDTO = {
      ...detail,
      kind,
      status: "idle",
      messages: [
        message(1, "user", "处理合成任务", "2026-11-16T00:00:01Z"),
        { ...message(2, "tool", "", finished), content: [{ type: "tool_result", tool_result: { call_id: "synthetic-call", content: "{}", is_error: false } }] },
      ],
    };
    const empty: RunSnapshot = { runs: new Map(), ends: new Map(), detached: new Map() };
    const view = threadOf(finishedDetail, empty, id);
    expect(view.canContinue).toBe(kind === "chat");
    expect(view.end).toEqual(kind === "chat" ? { kind: "incomplete" } : null);
  });
});

it("整理会话中的用户追问中断后仍可继续", () => {
  const followUp: ConversationDetailDTO = {
    ...detail,
    kind: "curation",
    status: "idle",
    messages: [...detail.messages, message(5, "user", "请查一下刚才那张专辑", finished)],
  };
  const empty: RunSnapshot = { runs: new Map(), ends: new Map(), detached: new Map() };
  const view = threadOf(followUp, empty, id);
  expect({ canContinue: view.canContinue, end: view.end }).toEqual({ canContinue: true, end: { kind: "incomplete" } });
});

describe("运行中插话", () => {
  const accepted = "00000000-0000-4000-8000-0000000000b1";
  const queuedAt = "2026-11-16T00:00:13Z";
  const events: RunEvent[] = [
    { type: "tool_started", step: 1, tool_started: { call_id: "c1", name: "list_albums", input: {} } },
    { type: "tool_finished", step: 1, tool_finished: { call_id: "c1", status: "succeeded", output: {}, truncated: false, untrusted: false } },
    { type: "input_queued", queued: { id: "00000000-0000-4000-8000-0000000000a1", text: "只看黑胶", context: null, queued_at: queuedAt } },
    { type: "input_accepted", step: 1, queued_id: "00000000-0000-4000-8000-0000000000a1", message_id: accepted },
    { type: "text", step: 2, text: "好的，只看黑胶。" },
    { type: "input_queued", queued: { id: "00000000-0000-4000-8000-0000000000a2", text: "再加上 CD", context: null, queued_at: queuedAt } },
  ];
  const view = events.reduce(applyRunEvent, emptyRunView);

  it("发消息开始的运行：并入的插话另起一个回合，key 是它落库的消息 ID；还没并入的排在最后", () => {
    const thread = threadOf(detail, snapshotWith({ userText: "这次的问题", baseSequence: 2, view }), id);
    expect(thread.turns.map((turn) => [turn.key, turn.userText])).toEqual([
      [detail.messages[0]?.id, "上一个问题"],
      ["live", "这次的问题"],
      [accepted, "只看黑胶"],
    ]);
    expect(thread.turns[1]?.items.map((item) => item.callId)).toEqual(["c1"]);
    expect(thread.turns[2]?.texts).toEqual(["好的，只看黑胶。"]);
    expect(thread.queued.map((entry) => entry.text)).toEqual(["再加上 CD"]);
  });

  it("接回（并进最后一个回合）时同样切开；回放省略了较早的事件时不显示队列", () => {
    const thread = threadOf(detail, snapshotWith({ view }), id);
    expect(thread.turns.map((turn) => turn.userText)).toEqual(["上一个问题", "这次的问题", "只看黑胶"]);
    // 第 4 条消息属于这次运行，由回放重新显示：落库部分保留到这次的用户消息为止。
    expect(thread.turns[1]?.items.map((item) => item.callId)).toEqual(["c1"]);
    expect(thread.turns[2]?.texts).toEqual(["好的，只看黑胶。"]);
    const gapped = threadOf(detail, snapshotWith({ view: { ...view, gap: true } }), id);
    expect(gapped.queued).toEqual([]);
  });
});

describe("回答好了的提示", () => {
  const done = (reason: string) => ({ kind: "done" as const, end: { reason: reason as "completed" } });

  it("完成、等回答、等确认而会话不在眼前时提示；会话开着且页面在前台、后台整理、其他结束原因不提示", () => {
    expect(answeredUnseen(done("completed"), id, "chat")).toBe(true);
    expect(answeredUnseen(done("awaiting_confirmation"), id, undefined)).toBe(true);
    expect(answeredUnseen(done("cancelled"), id, "chat")).toBe(false);
    expect(answeredUnseen({ kind: "disconnected" }, id, "chat")).toBe(false);
    expect(answeredUnseen(done("completed"), id, "curation")).toBe(false);
    const unmark = markViewing(id);
    expect(answeredUnseen(done("awaiting_answer"), id, "chat")).toBe(false);
    unmark();
  });
});
