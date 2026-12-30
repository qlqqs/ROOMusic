import { useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { FailureNotice, LoadFailure, Notice, Skeleton } from "../../../shared/ui";
import type { SettingsDTO, StewardMode } from "../api/decoders";
import { noDismissed, pageIdentityOf, playbackIdentityOf, requestContextOf, visibleContextOf } from "../context/context";
import { ContextChips } from "../context/context-chips";
import { usePageContext, usePlaybackContext } from "../context/host";
import {
  appendDraft,
  dockEpoch,
  draftOf,
  saveDraft,
  setDismissedContext,
  setNewConversationMode,
  setNewConversationModel,
  setViewNotice,
  useDismissedContext,
  useDockState,
  useDraft,
  useViewNotice,
} from "../dock-store";
import { isMissingConversation, useCachedLastSequence, useConversation, useCreateConversation, useMarkRead, usePatchConversation } from "../hooks/use-conversations";
import { placePlans, useConversationPlans, useReviewSnapshot } from "../hooks/use-plans";
import { useAttachRun, useRunDetached, useStartRun, useStewardDisabledCheck, useThread } from "../hooks/use-run";
import { effectiveModelOf, readinessOf } from "../hooks/use-steward-settings";
import { supersedePlans } from "../run/plan-store";
import { reviewViewOf } from "../run/review-store";
import { queueRunMessage, stopRun, whenRunSettled, withdrawRunMessage } from "../run/run-store";
import { markViewing } from "../run/viewing";
import { Composer } from "./composer";
import { ContextRing } from "./context-ring";
import { ModeMenu, nextMode } from "./mode-menu";
import { ModelMenu } from "./model-menu";
import { PlanCard } from "./plan-card";
import { ReviewResult } from "./review-result";
import { SetupGuide } from "./setup-guide";
import { ConversationIntro, EmptyConversation, SuggestionList } from "./suggestions";
import { QuestionCard } from "./question-card";
import { pendingQuestionOf, Thread } from "./thread";
import styles from "./thread.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type ConversationViewProps = {
  /** null 是空白的新对话：发第一条消息时才创建会话。 */
  conversationId: string | null;
  settings: SettingsDTO;
  name: string;
  /** 新对话创建后：面板记下这个会话，整页换成它的地址。 */
  onCreated: (id: string) => void;
  /**
   * 整页宽屏（≥768px）：对话内容与输入框收进整页给出的同一列；空白新对话把开头、输入框与建议放在一起居中。面板与手机整页不传。
   */
  wide?: boolean;
};

const createMessages: Readonly<Record<string, string>> = {
  get steward_not_configured() { return messagesFor(stewardMessages).cmNotConfigured; },
  get provider_no_tool_support() { return messagesFor(stewardMessages).reqNoTools; },
  get steward_disabled() { return messagesFor(stewardMessages).stewardDisabled; },
  get conversation_busy() { return messagesFor(stewardMessages).cmBusy; },
  // M7 D：自动整理的会话模式固定，后台方案由后台自己处理。
  get curation_conversation() { return messagesFor(stewardMessages).cmCurationConversation; },
  get curation_plan() { return messagesFor(stewardMessages).cmCurationPlan; },
  get queue_full() { return messagesFor(stewardMessages).cmQueueFull; },
};

const noticeTitles = {
  get create() { return messagesFor(stewardMessages).ntCreate; },
  get model() { return messagesFor(stewardMessages).ntModel; },
  get mode() { return messagesFor(stewardMessages).ntMode; },
  get new_model() { return messagesFor(stewardMessages).ntNewModel; },
  get queue() { return messagesFor(stewardMessages).ntQueue; },
  get withdraw() { return messagesFor(stewardMessages).ntWithdraw; },
} as const;

/**
 * 一个会话的对话区（面板与整页共用）：对话内容、修改方案、结束说明与输入框。未配置时没有输入框，换成配置引导。
 * 调用方以会话 ID 为 key 渲染；草稿、草稿里点掉的上下文标签与提示按会话存在内存里，切回来还在。
 * 发消息时带上没被点掉的页面上下文（正在看、正在播放），发出后点掉的标签恢复；继续不带上下文。
 * 有未处理的方案时仍可发消息，发出即作废方案（C6）；模式在空白新对话里随创建会话提交，已有会话经 PATCH 切换，
 * 正在回答或有未处理的方案时不能切换。审查过（或正在审查）的方案显示为审查结果（C7），转给用户确认的项在其中确认。
 * C10：打开时标记已读；会话正在运行而本页没有这次运行（刷新、另一个标签页、重新打开）时接回它的事件流；
 * 挂载期间登记“正停在这个会话里”，运行结束时先标记已读再刷新未读数。
 * 运行中插话：正在回答时发出的消息进入待并入队列，管家在下一步开始前看到；并入前可以撤回，文字回到输入框。
 * 后台自动整理的对话不能插话，回答时照旧不能发送。
 */
export function ConversationView({ conversationId, settings, name, onCreated, wide = false }: ConversationViewProps) {
  const m = useMessages(stewardMessages);
  const detail = useConversation(conversationId);
  const view = useThread(conversationId, detail.data);
  const attach = useAttachRun();
  const markRead = useMarkRead();
  const startRun = useStartRun();
  const cachedLastSequence = useCachedLastSequence();
  const [withdrawing, setWithdrawing] = useState<ReadonlySet<string>>(() => new Set());
  const input = useRef<HTMLTextAreaElement>(null);
  const checkDisabled = useStewardDisabledCheck();
  const create = useCreateConversation();
  const patch = usePatchConversation();
  const dock = useDockState();
  const draftKey = conversationId ?? "new";
  // 草稿与提示在 store 里：新对话创建后对话区按新会话重新挂载，之前的请求失败时写回的文字与提示照样显示。
  const draft = useDraft(draftKey);
  const failure = useViewNotice(draftKey);
  const setDraft = (text: string) => saveDraft(draftKey, text);
  const pageContext = usePageContext();
  const playbackContext = usePlaybackContext();
  const dismissed = useDismissedContext(draftKey);
  const shownContext = visibleContextOf(pageContext, playbackContext, dismissed);

  function dismissContext(key: "page" | "playback") {
    if (key === "page" && pageContext !== null) setDismissedContext(draftKey, { ...dismissed, page: pageIdentityOf(pageContext) });
    if (key === "playback" && playbackContext !== null) setDismissedContext(draftKey, { ...dismissed, playback: playbackIdentityOf(playbackContext) });
  }

  const readiness = readinessOf(settings);
  const running = view.run !== null;
  // 会话在运行而本页还没有接上（马上会接回），或接不回来了：不能发送。
  const elsewhere = !running && detail.data?.status === "running";
  const detachedAt = useRunDetached(conversationId);
  const detached = elsewhere && conversationId !== null && detachedAt === detail.data?.updated_at;

  useEffect(() => (conversationId === null ? undefined : markViewing(conversationId)), [conversationId]);
  // 打开时标记已读一次（对话区按会话 ID 重新挂载，每次打开都会标）。
  const marked = useRef(false);
  const loaded = detail.data;
  useEffect(() => {
    if (conversationId === null || loaded === undefined || marked.current) return;
    marked.current = true;
    void markRead(conversationId, loaded.unread === true);
  }, [conversationId, loaded, markRead]);
  useEffect(() => {
    if (conversationId !== null && loaded !== undefined && loaded.status === "running" && !running) attach(conversationId, loaded);
  }, [conversationId, loaded, running, attach]);
  const creating = create.isPending;
  const plans = useConversationPlans(conversationId, detail.data, running);
  const placedPlans = placePlans(view.turns, plans);
  const reviews = useReviewSnapshot();
  const planOpen = plans.some((entry) => entry.phase === "pending" || entry.phase === "submitting");
  const mode: StewardMode = conversationId === null ? (dock.newMode ?? settings.default_mode) : (detail.data?.mode ?? "assistant");
  // 自动整理的会话（M7 D）：模式固定为 steward，后台的方案只读（需要人决定的项已成为例外）。
  const curation = conversationId !== null && detail.data?.kind === "curation";
  const modeLocked = running || elsewhere || planOpen || creating || patch.isPending || curation;

  /** 发出输入框里的文字；choice 是点选择题选项时的选项文字，这时输入框里的草稿不动。 */
  async function send(choice?: string) {
    const fromDraft = choice === undefined;
    const text = (choice ?? draft).trim();
    if (text === "") return;
    const context = requestContextOf(pageContext, playbackContext, dismissed);
    setViewNotice(draftKey, null);
    if (fromDraft) {
      setDraft("");
      setDismissedContext(draftKey, noDismissed);
    }
    // 开流前失败：文字回到输入框（期间没有新输入时），点掉的标签也一起放回；点选项发出的不放回输入框。
    const restore = (key: string) => {
      if (!fromDraft || draftOf(key) !== "") return;
      saveDraft(key, text);
      setDismissedContext(key, dismissed);
    };
    // 每次异步返回后先核对：期间登出或换了用户（例如请求得到 401）时，草稿、提示与导航都属于上一个人，不再写。
    const started = dockEpoch();
    const stale = () => dockEpoch() !== started;
    if (conversationId !== null) {
      let baseSequence = view.lastSequence;
      if (view.run !== null) {
        // 正在回答：插话。服务端已经没有这次运行（回答刚好结束），或本页正在停止、收尾时，等收尾完按普通消息发。
        if (view.run.phase === "running" && !curation) {
          const queued = await queueRunMessage(conversationId, text, context);
          if (stale() || queued.kind === "queued") return;
          if (queued.kind === "failed") {
            restore(draftKey);
            setViewNotice(draftKey, { action: "queue", error: queued.error });
            checkDisabled(queued.error);
            return;
          }
        }
        await whenRunSettled(conversationId);
        if (stale()) return;
        // 收尾时已重读会话，这时组件可能还没按新的详情重绘：序号取缓存里的。
        baseSequence = cachedLastSequence(conversationId) ?? baseSequence;
      }
      const result = await startRun(conversationId, text, baseSequence, context);
      if (stale()) return;
      // 后端收下新消息时把未处理的方案标为作废。
      if (result.started && planOpen) supersedePlans(conversationId, detail.data);
      if (!result.started && result.failure !== null) restore(draftKey);
      return;
    }
    let id: string;
    try {
      id = (await create.mutateAsync(dock.newMode ?? settings.default_mode)).id;
    } catch (error) {
      if (stale()) return;
      restore(draftKey);
      setViewNotice(draftKey, { action: "create", error });
      checkDisabled(error);
      return;
    }
    if (stale()) return;
    // 新会话默认回到 assistant：选过的模式已经写进这个会话。
    setNewConversationMode(null);
    const model = dock.newModel;
    setNewConversationModel(null);
    if (model !== null) {
      try {
        await patch.mutateAsync({ id, patch: { model } });
      } catch (error) {
        if (stale()) return;
        // 会话已经建好：换到它，消息先不发（模型不是用户选的那个），文字留在输入框里，提示模型没有切换成功。
        restore(id);
        setViewNotice(id, { action: "new_model", error });
        onCreated(id);
        return;
      }
      if (stale()) return;
    }
    // 先登记运行再换到新会话：新会话的对话区一出现就能看到这次运行。开流前被拒绝时文字回到新会话的输入框。
    const run = startRun(id, text, 0, context);
    onCreated(id);
    const result = await run;
    if (!stale() && !result.started && result.failure !== null) restore(id);
  }

  /** 撤回一条待并入的插话：成功时文字接回输入框；已经并入时什么也不做（它随即出现在对话里）。 */
  async function withdraw(queuedId: string) {
    if (conversationId === null || withdrawing.has(queuedId)) return;
    const started = dockEpoch();
    setWithdrawing((current) => new Set(current).add(queuedId));
    const result = await withdrawRunMessage(conversationId, queuedId);
    setWithdrawing((current) => {
      const next = new Set(current);
      next.delete(queuedId);
      return next;
    });
    if (dockEpoch() !== started) return;
    setViewNotice(draftKey, result.kind === "failed" ? { action: "withdraw", error: result.error } : null);
    if (result.kind === "withdrawn" && result.text !== null) appendDraft(draftKey, [result.text]);
  }

  function continueRun() {
    if (conversationId === null) return;
    // 继续不带上下文：原用户消息的上下文保持发送时的样子。
    void startRun(conversationId, null, view.lastSequence, null);
  }

  function selectModel(model: string) {
    setViewNotice(draftKey, null);
    if (conversationId === null) {
      setNewConversationModel(model);
      return;
    }
    const started = dockEpoch();
    patch.mutate(
      { id: conversationId, patch: { model } },
      {
        onError: (error) => {
          if (dockEpoch() === started) setViewNotice(draftKey, { action: "model", error });
        },
      },
    );
  }

  function selectMode(next: StewardMode) {
    if (modeLocked || next === mode) return;
    setViewNotice(draftKey, null);
    if (conversationId === null) {
      setNewConversationMode(next === "assistant" ? null : next);
      return;
    }
    const started = dockEpoch();
    patch.mutate(
      { id: conversationId, patch: { mode: next } },
      {
        onError: (error) => {
          if (dockEpoch() === started) setViewNotice(draftKey, { action: "mode", error });
        },
      },
    );
  }

  // 整页宽屏时加载中、读取失败与底部的设置引导也收进对话那一列（data-wide），与标题、输入框对齐。
  const column = wide ? "" : undefined;
  if (conversationId !== null && detail.isPending) return <div className={styles.loading} data-wide={column}><Skeleton label={m.loadingConversation} /></div>;
  if (conversationId !== null && detail.isError && detail.data === undefined) {
    const missing = isMissingConversation(detail.error);
    return (
      <div className={styles.loading} data-wide={column}>
        {missing ? <Notice tone="warning">{m.conversationMissing}</Notice> : <LoadFailure error={detail.error} onRetry={detail.refetch} title={m.loadConversationFailed} />}
      </div>
    );
  }

  const ready = readiness === "ready";
  const currentModel = conversationId === null ? (dock.newModel ?? "") : (detail.data?.model ?? "");
  const conversationModel = currentModel === "" ? effectiveModelOf(settings) : currentModel;
  // 审查模型（C7）：空字符串表示与对话同一个模型，这时说明独立性有限（A8）。
  const reviewModel = settings.review_model ?? "";
  const sameReviewModel = reviewModel === "" || reviewModel === conversationModel;
  /** 会话详情里这份方案的完整内容（含审查已处理的项）。 */
  const storedPlanOf = (planId: string) =>
    detail.data?.pending_plan?.plan_id === planId ? detail.data.pending_plan : detail.data?.plans?.find((plan) => plan.plan_id === planId);
  const placeholder = view.turns.length === 0 ? m.askName(name) : m.replyName(name);
  const contextLength = settings.probe_result?.models.find((model) => model.id === conversationModel)?.context_length ?? null;
  // 等回答的选择题贴在输入框正上方（能作答、不在回答中时）；回答之后它回到对话里，作为只读的记录。
  const answerable = ready && conversationId !== null && !curation;
  const pendingQuestion = answerable && !running && !elsewhere ? pendingQuestionOf(view.turns) : null;
  /** 点一条建议：先把文字写进输入框（同步渲染），再聚焦并把光标放到末尾；不自动发送。 */
  const pick = (text: string) => {
    flushSync(() => setDraft(text));
    const element = input.current;
    if (element === null) return;
    element.focus();
    element.setSelectionRange(text.length, text.length);
  };
  const notice =
    failure === null ? null : <FailureNotice error={failure.error} context="write" messages={createMessages} title={noticeTitles[failure.action]} />;
  // 整页宽屏的空白新对话：[开头, 输入框, 建议]；其余是 [对话内容, 输入框]。输入框始终是第二个子元素，
  // 从空白变成有内容时不重新挂载（焦点不丢）。data-steward-blank 让整页在这时把“新对话”标题只留给读屏。
  const blank = wide && ready && view.turns.length === 0 && view.end === null;
  return (
    <>
      {blank ? (
        <div className={styles.blankIntro} data-steward-blank="">
          <ConversationIntro name={name} wide />
          {notice}
        </div>
      ) : (
        <Thread
          wide={wide}
          view={view}
          busy={running}
          onContinue={continueRun}
          onAnswer={conversationId === null || curation ? undefined : (choice) => void send(choice)}
          onWithdraw={conversationId === null ? undefined : (queuedId) => void withdraw(queuedId)}
          contextLength={contextLength}
          dockedQuestion={pendingQuestion?.key ?? null}
          withdrawing={withdrawing}
          plans={placedPlans}
          renderPlan={(placed, turn) => {
            if (conversationId === null) return null;
            const planId = placed.entry.plan.plan_id;
            const stored = storedPlanOf(planId) ?? placed.entry.plan;
            const reviewState = reviews.get(planId);
            const review = reviewViewOf(reviewState, stored, running);
            if (review !== null) {
              return (
                <ReviewResult
                  key={planId}
                  conversationId={conversationId}
                  entry={placed.entry}
                  plan={stored}
                  view={review}
                  reviewState={reviewState}
                  items={turn.items}
                  baseSequence={view.lastSequence}
                  busy={running || elsewhere || curation}
                  resumable={!curation && view.canContinue && view.unfinishedPlans.has(planId)}
                  onContinue={continueRun}
                  name={name}
                  conversationModel={conversationModel}
                  mode={mode}
                />
              );
            }
            return (
              <PlanCard
                key={placed.entry.plan.plan_id}
                conversationId={conversationId}
                entry={placed.entry}
                items={turn.items}
                baseSequence={view.lastSequence}
                busy={running || elsewhere || curation}
                resumable={!curation && view.canContinue && view.unfinishedPlans.has(placed.entry.plan.plan_id)}
                onContinue={continueRun}
                name={name}
                autoApprove={mode === "assistant"}
              />
            );
          }}
          empty={ready ? <EmptyConversation name={name} page={pageContext} onPick={pick} /> : null}
          footer={
            <>
              {notice}
              {!ready && view.turns.length === 0 ? <SetupGuide readiness={readiness} name={name} /> : null}
            </>
          }
        />
      )}
      {ready ? (
        <Composer
          wide={wide}
          value={draft}
          onChange={setDraft}
          placeholder={placeholder}
          running={running}
          queueable={running && !curation}
          stopping={view.run?.phase === "stopping"}
          sendDisabled={elsewhere || creating}
          onSend={() => void send()}
          onStop={() => conversationId !== null && stopRun(conversationId)}
          note={detached ? m.detachedNote : undefined}
          hint={
            curation
              ? m.hintCuration
              : running
              ? m.hintRunning
              : planOpen
              ? m.hintPlanOpen
              : view.unfinishedPlans.size > 0 && view.canContinue
                ? m.hintUnfinished
                : mode === "steward" && sameReviewModel
                  ? m.hintSameModel
                  : undefined
          }
          meter={<ContextRing turns={view.turns} contextLength={contextLength} />}
          above={pendingQuestion === null ? undefined : <QuestionCard key={pendingQuestion.key} question={pendingQuestion.question} answer={null} busy={creating} onAnswer={(choice) => void send(choice)} />}
          onShiftTab={modeLocked ? undefined : () => selectMode(nextMode(mode))}
          inputRef={input}
          context={<ContextChips page={shownContext.page} playback={shownContext.playback} onDismiss={dismissContext} />}
          tools={
            <>
            {curation ? null : <ModeMenu current={mode} disabled={modeLocked} onSelect={selectMode} />}
            <ModelMenu
              current={currentModel}
              defaultModel={effectiveModelOf(settings)}
              models={settings.probe_result?.models ?? []}
              reviewModel={mode === "steward" ? reviewModel : null}
              disabled={patch.isPending}
              onSelect={selectModel}
            />
            </>
          }
        />
      ) : view.turns.length === 0 ? null : (
        <div className={styles.guideDock} data-wide={column}>
          <SetupGuide readiness={readiness} name={name} compact />
        </div>
      )}
      {blank ? (
        <div className={styles.blankSuggestions}>
          <SuggestionList page={pageContext} onPick={pick} wide />
        </div>
      ) : null}
    </>
  );
}
