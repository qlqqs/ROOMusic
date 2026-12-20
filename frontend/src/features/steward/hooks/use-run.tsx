import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { type ApiResponse, isHttpFailure } from "../../../shared/api";
import { ToastAction, useToast } from "../../../shared/ui";
import { useCallback, useMemo, useSyncExternalStore } from "react";
import { useViewerScope } from "../../auth";
import { stewardKeys } from "../query-keys";
import type { ConversationDetailDTO, MessageDTO } from "../api/decoders";
import type { StewardRequestContext } from "../context/context";
import { useStewardHost } from "../context/host";
import { appendDraft, setDockConversation, setDockOpen } from "../dock-store";
import { compactedTurnKeyOf, isIncomplete, mergeCitations, type QueuedInput, runBaseSequenceOf, runSegmentsOf, type Turn, turnsFromMessages } from "../run/reduce";
import { rememberPlan, unfinishedPlanIdsOf } from "../run/plan-store";
import { reviewFinished, reviewStarted, settleReviews } from "../run/review-store";
import { type ActiveRun, attachRun, getRunSnapshot, type RunEnd, type RunSnapshot, type StartResult, startRun, type StartRunParams, subscribeRuns } from "../run/run-store";
import { isViewing } from "../run/viewing";
import { refreshAfterRun, refreshConversation } from "../run/refresh";
import { toolDataScopeOf } from "../tool-labels";
import { isStewardDisabled, useStewardEntry } from "./use-steward-settings";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

const noRunning: ReadonlySet<string> = new Set();

/** 本页发起、还没结束的运行的会话 ID：只在这个集合变了时重绘，运行里的流式事件不影响会话列表。 */
export function useRunningConversations(): ReadonlySet<string> {
  const key = useSyncExternalStore(subscribeRuns, () => [...getRunSnapshot().runs.keys()].join(","));
  return useMemo(() => (key === "" ? noRunning : new Set(key.split(","))), [key]);
}

/** 这个会话接不回来时记下的会话版本（updated_at）；没有记录时是 undefined。 */
export function useRunDetached(id: string | null): string | undefined {
  return useSyncExternalStore(subscribeRuns, () => (id === null ? undefined : getRunSnapshot().detached.get(id)));
}

/** 请求被拒绝是因为管理员关闭了成员使用管家：设置重读后入口随之隐藏、整页显示说明。 */
export function useStewardDisabledCheck() {
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  return useCallback(
    (error: unknown, disabled = isStewardDisabled(error)) => {
      if (disabled) void queryClient.invalidateQueries({ queryKey: stewardKeys.settings(generation) });
    },
    [queryClient, generation],
  );
}

/**
 * 运行的回调（发起与接回共用）：
 * 运行结束后标记已读（用户还停在这个会话里时）并重读会话、列表与设置；改了收藏、歌单、播放历史、曲库或记忆的工具每结束一次，
 * 就让那类数据的查询失效（播放类不用，分区事件会推过来）。没有登记数据类别、但后端标为写入的工具（接口工具、方案项）成功后按曲库刷新，
 * 打开的专辑页、外部匹配与问题列表随之重读。
 * 运行里出现的修改方案记进方案的 store；审查的开始与结论记进审查的 store，开始审查时重读会话，取得送审方案的各项（审查事件里只有方案 ID）。
 * 接回时较早的事件已经省略（history_gap）：重读会话，以落库内容为准。
 * 运行中插话没有并入：文字按顺序接回这个会话的输入框，弹出提示。
 * 回答好了（完成、等确认、等回答）而这个会话不在眼前（没打开，或页面在后台）时，弹“{名字}回答好了”，“查看”打开它；后台自动整理的会话不弹。
 */
function useRunCallbacks() {
  const m = useMessages(stewardMessages);
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  const { refreshData } = useStewardHost();
  const toast = useToast();
  const { name } = useStewardEntry();
  return useCallback(
    (conversationId: string) => ({
      refresh: () => refreshAfterRun(queryClient, generation, conversationId),
      onToolFinished: (name: string, result: { write: boolean; succeeded: boolean }) => {
        const scope = toolDataScopeOf(name);
        if (scope === "memories") void queryClient.invalidateQueries({ queryKey: stewardKeys.memories(generation) });
        else if (scope !== null) refreshData(scope);
        else if (result.write && result.succeeded) refreshData("catalog");
      },
      onPlan: (plan: Parameters<NonNullable<StartRunParams["onPlan"]>>[0]) => rememberPlan(conversationId, plan),
      onEnd: (end: RunEnd | null) => {
        // 审查中被取消或保存失败时流以 done 或断开结束、没有 review_finished：不再显示“审查中”，以重读的落库内容为准。
        settleReviews(conversationId);
        const detail = queryClient.getQueryData<ApiResponse<ConversationDetailDTO>>(stewardKeys.conversation(generation, conversationId))?.data;
        if (answeredUnseen(end, conversationId, detail?.kind)) {
          toast.show({ key: `steward-answered:${conversationId}`, tone: "success", message: m.nameAnswered(name), action: <ViewAnswer conversationId={conversationId} /> });
        }
      },
      onReview: (event: Parameters<NonNullable<StartRunParams["onReview"]>>[0]) => {
        if (event.type === "review_finished") {
          reviewFinished(conversationId, event.review);
          return;
        }
        reviewStarted(conversationId, event.plan_id, event.model);
        void refreshConversation(queryClient, generation, conversationId).catch(() => undefined);
      },
      onGap: () => void queryClient.invalidateQueries({ queryKey: stewardKeys.conversation(generation, conversationId) }),
      onReturned: (texts: string[]) => {
        appendDraft(conversationId, texts);
        toast.show({ tone: "warning", message: m.interjectReturned, key: `steward-returned:${conversationId}`, duration: 8_000 });
      },
    }),
    [queryClient, generation, refreshData, toast, name, m],
  );
}

const answeredReasons: ReadonlySet<string> = new Set(["completed", "awaiting_answer", "awaiting_confirmation"]);

/** 回答好了而这个会话不在眼前：以完成、等回答或等确认结束，会话没打开或页面在后台，并且不是后台自动整理的会话。 */
export function answeredUnseen(end: RunEnd | null, conversationId: string, kind: string | undefined): boolean {
  if (end?.kind !== "done" || !answeredReasons.has(end.end.reason ?? "") || kind === "curation") return false;
  return !isViewing(conversationId) || document.visibilityState !== "visible";
}

/** 提示里的“查看”：宽屏且不在整页对话时在面板里打开，否则转到整页对话。 */
function ViewAnswer({ conversationId }: { conversationId: string }) {
  const m = useMessages(stewardMessages);
  const navigate = useNavigate();
  const pathname = useRouterState({ select: (state) => state.location.pathname });
  function open() {
    if (!pathname.startsWith("/steward") && window.matchMedia("(min-width: 768px)").matches) {
      setDockConversation(conversationId);
      setDockOpen(true, { focus: true });
      return;
    }
    void navigate({ to: "/steward/$conversationId", params: { conversationId } });
  }
  return <ToastAction onClick={open}>{m.view}</ToastAction>;
}

/**
 * 发消息（text）或从现有历史继续（null），context 是随消息发的页面上下文（继续时为 null）；action 是对一份方案的决定（C6）
 * 或重新审查（C7），text 为 null。开流前得到 steward_disabled 时重读设置。
 */
export function useStartRun() {
  const callbacksOf = useRunCallbacks();
  const checkDisabled = useStewardDisabledCheck();
  return useCallback(
    async (
      conversationId: string,
      text: string | null,
      baseSequence: number,
      context: StewardRequestContext | null,
      action: Pick<StartRunParams, "decision" | "review"> = {},
    ): Promise<StartResult> => {
      const result = await startRun({ conversationId, text, baseSequence, context, ...callbacksOf(conversationId), ...action });
      if (!result.started && isHttpFailure(result.failure, 403, "steward_disabled")) checkDisabled(null, true);
      return result;
    },
    [callbacksOf, checkDisabled],
  );
}

/**
 * 接回正在运行的会话（C10，刷新页面、另一个标签页、重新打开）：已落库的消息保留到这次运行开始之前，回放的内容并进最后一个回合。
 * 已经接着或接不回来（同一版本的会话详情）时什么也不做。
 */
export function useAttachRun() {
  const callbacksOf = useRunCallbacks();
  return useCallback(
    (conversationId: string, detail: ConversationDetailDTO) =>
      attachRun({ conversationId, baseSequence: runBaseSequenceOf(detail), marker: detail.updated_at, ...callbacksOf(conversationId) }),
    [callbacksOf],
  );
}

/**
 * 对话里要显示的内容：
 * - turns：已落库的回合；有本页的运行时只取运行开始前的消息，运行的部分接在后面（发消息是新回合，继续是并进最后一个回合）；
 * - live：最后一个回合是否还在进行（过程不收起，显示进行中的条目与光标）；
 * - waiting：运行在等模型的下一段输出；
 * - end：最后一次运行的结束信息；本页没有记录时，最后一条消息是用户或工具消息就是“没有完成”；
 * - canContinue：落库内容确实没有完成（最后一条是用户或工具消息，或有已确认但还没执行完的方案；会话空闲、本页没有运行），
 *   继续接口才不会得到 nothing_to_continue；
 * - unfinishedPlans：已确认但还没执行完的方案（C6），由方案卡片给出“继续”，结束说明不再重复这个按钮；
 * - compactedAfter：显示摘要提示的回合。正在运行的步骤还没读回详情时，在当前回合显示提示。
 * - queued：运行中插话的待并入队列，排在对话最后；并入了的插话各自开始一个新回合（runSegmentsOf）。
 * 接回时较早的事件已经省略（history_gap）：收到的内容不完整，显示全部落库内容，运行只给出进行中的状态。
 */
export type ThreadView = {
  turns: Turn[];
  live: boolean;
  waiting: boolean;
  run: ActiveRun | null;
  end: RunEnd | { kind: "incomplete" } | null;
  canContinue: boolean;
  unfinishedPlans: ReadonlySet<string>;
  lastSequence: number;
  compactedAfter: string | null;
  queued: readonly QueuedInput[];
};

/** 落库回合的截止序号：有本页的运行、且没有省略事件时，只取运行开始前的消息；否则是 null（全部落库内容）。 */
const storedCutoffOf = (run: ActiveRun | null): number | null => (run === null || run.view.gap ? null : run.baseSequence);

function storedTurnsOf(messages: readonly MessageDTO[], cutoff: number | null): Turn[] {
  return turnsFromMessages(cutoff === null ? messages : messages.filter((message) => message.sequence <= cutoff));
}

export function threadOf(detail: ConversationDetailDTO | undefined, snapshot: RunSnapshot, id: string | null): ThreadView {
  const run = id === null ? null : (snapshot.runs.get(id) ?? null);
  const stored = storedTurnsOf(detail?.messages ?? [], storedCutoffOf(run));
  return composeThread(detail, run, id === null ? undefined : snapshot.ends.get(id), stored);
}

/** stored 是落库的回合（storedTurnsOf），不修改它：完成的回合保持同一引用，对话里它们的回答不重新解析。 */
function composeThread(detail: ConversationDetailDTO | undefined, run: ActiveRun | null, storedEnd: RunEnd | undefined, stored: readonly Turn[]): ThreadView {
  const messages = detail?.messages ?? [];
  const gap = run?.view.gap === true;
  const turns = [...stored];
  if (run !== null && !gap) {
    const { head: first, rest: accepted } = runSegmentsOf(run.view);
    const last = turns.at(-1);
    if (run.userText !== null || last === undefined) {
      turns.push({ key: "live", userText: run.userText, items: first.items, texts: first.texts, citations: first.citations, usage: first.usage, startedAt: null, endedAt: null });
    } else {
      // 继续或确认方案：并进最后一个回合。同一个调用（确认后执行的方案项）用运行里的状态替换落库的，位置不变；
      // 新的调用排在后面，它们之前的文字段数加上回合里已有的。
      const live = new Map(first.items.map((item) => [item.callId, item]));
      const items = last.items.map((item) => {
        const current = live.get(item.callId);
        if (current === undefined) return item;
        live.delete(item.callId);
        return { ...current, textsBefore: item.textsBefore };
      });
      for (const item of live.values()) items.push({ ...item, textsBefore: item.textsBefore + last.texts.length });
      turns[turns.length - 1] = { ...last, items, texts: [...last.texts, ...first.texts], citations: mergeCitations(last.citations, first.citations), usage: [...last.usage, ...first.usage] };
    }
    // 运行中并入的插话：各自是一个新回合，key 是它落库的消息 ID。
    for (const segment of accepted) {
      turns.push({ key: segment.key ?? "live", userText: segment.userText, items: segment.items, texts: segment.texts, citations: segment.citations, usage: segment.usage, startedAt: null, endedAt: null });
    }
  }
  const unfinishedPlans = run === null ? unfinishedPlanIdsOf(detail) : new Set<string>();
  const endsWithCurationResult = detail?.kind === "curation" && messages.at(-1)?.role === "tool";
  const canContinue = run === null && detail?.status === "idle" && (unfinishedPlans.size > 0 || (!endsWithCurationResult && isIncomplete(messages)));
  let end: ThreadView["end"] = null;
  if (run === null || run.phase === "settling") {
    if (storedEnd !== undefined) end = storedEnd;
    else if (canContinue) end = { kind: "incomplete" };
  }
  const live = run !== null && run.phase !== "settling";
  const liveBoundary = run?.view.compactedThrough;
  const through = liveBoundary ?? detail?.summary_through_message_id;
  const boundaryTurn = through ? compactedTurnKeyOf(messages, through) : null;
  const compactedAfter = liveBoundary && !turns.some((turn) => turn.key === boundaryTurn) ? (turns.at(-1)?.key ?? null) : boundaryTurn;
  return {
    turns,
    live,
    waiting: run !== null && live && (gap || run.view.waiting),
    run,
    end,
    canContinue,
    unfinishedPlans,
    lastSequence: messages.at(-1)?.sequence ?? 0,
    compactedAfter,
    queued: run === null || gap ? [] : run.view.queued,
  };
}

/** 只订阅这个会话的运行与结束信息：别的会话的流式事件不让对话重绘；落库的回合只在会话详情或运行的起点变了时重建。 */
export function useThread(id: string | null, detail: ConversationDetailDTO | undefined): ThreadView {
  const run = useSyncExternalStore(subscribeRuns, () => (id === null ? null : (getRunSnapshot().runs.get(id) ?? null)));
  const end = useSyncExternalStore(subscribeRuns, () => (id === null ? undefined : getRunSnapshot().ends.get(id)));
  const messages = detail?.messages;
  const cutoff = storedCutoffOf(run);
  const stored = useMemo(() => storedTurnsOf(messages ?? [], cutoff), [messages, cutoff]);
  return useMemo(() => composeThread(detail, run, end, stored), [detail, run, end, stored]);
}
