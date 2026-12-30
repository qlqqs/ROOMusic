import { Clock3, Undo2 } from "lucide-react";
import { Fragment, memo, type ReactNode, useEffect, useMemo, useRef } from "react";
import { useDelayedFlag } from "../../../shared/lib/use-delayed-flag";
import { Button, Spinner } from "../../../shared/ui";
import { useStewardHost } from "../context/host";
import { narrationIndexesOf, type QueuedInput, type StepItem, type Turn, turnElapsedMs } from "../run/reduce";
import type { PlacedPlan } from "../hooks/use-plans";
import type { ThreadView } from "../hooks/use-run";
import { Answer } from "./answer";
import { type Question, QuestionCard, questionOf } from "./question-card";
import { reportOf, type ReportDTO } from "../report/decoders";
import { ReportCard } from "../report/report-card";
import { RunEnded } from "./run-ended";
import { draftIndexOf, draftsOfTurn, type StewardDraftPlaylist } from "../draft/drafts";
import { Citations } from "./sources";
import { Steps } from "./steps";
import { TurnUsage } from "./turn-usage";
import styles from "./thread.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";
import { PRIVATE_PROPS } from "../../../shared/diagnostics";

const nonEmpty = (text: string) => text.trim() !== "";

/** 回合里管家的选择题（ask_user 成功的调用），按出现顺序。 */
function questionsOf(turn: Turn): { key: string; question: Question }[] {
  return turn.items.flatMap((item) => {
    const question = item.name === "ask_user" && item.status === "succeeded" ? questionOf(item.input) : null;
    return question === null ? [] : [{ key: item.callId, question }];
  });
}

/** 回合里写下的问题报告（file_issue_report 成功的调用），按出现顺序；复查更新同一份报告时每次都留一张卡片，显示最新状态。 */
function reportsOf(turn: Turn): { key: string; report: ReportDTO }[] {
  return turn.items.flatMap((item) => {
    const report = item.name === "file_issue_report" && item.status === "succeeded" ? reportOf(item.output) : null;
    return report === null ? [] : [{ key: item.callId, report }];
  });
}

/** 还没回答的选择题：最后一个回合的最后一道题（下一回合用户的话就是回答，所以只可能在最后一个回合）；没有时是 null。 */
export function pendingQuestionOf(turns: readonly Turn[]): { key: string; question: Question } | null {
  const last = turns.at(-1);
  return last === undefined ? null : (questionsOf(last).at(-1) ?? null);
}

/** 播放类工具：回合里有成功的调用时，最后一个回合的回答末尾显示播放控制卡。 */
const playbackTools = new Set(["play_tracks", "control_playback", "edit_queue", "transfer_playback"]);

/** 回合里最后一次成功的播放类调用作用的播放区（转移播放是目标播放区）；没有写播放区时是 null（正在控制的那个）。没有这类调用时返回 null。 */
export function playbackZoneOf(items: readonly StepItem[]): { zoneId: string | null } | null {
  for (const item of [...items].reverse()) {
    if (!playbackTools.has(item.name) || item.status !== "succeeded") continue;
    const input = typeof item.input === "object" && item.input !== null ? (item.input as Record<string, unknown>) : {};
    const zone = item.name === "transfer_playback" ? input["target_zone_id"] : input["zone_id"];
    return { zoneId: typeof zone === "string" ? zone : null };
  }
  return null;
}

/**
 * 一个回合：用户的话（右侧浅底），过程，然后是回答。一段文字之后还有执行过的工具调用时，它是过程里的话（“我查一下”），排进过程；
 * 回答区只留其余的文字。有修改方案时，方案卡片排在提出它的那一步的文字之后，确认之后的回答接在卡片下面。
 * 歌单草稿卡、管家的问题报告卡片与选择题（ask_user）排在这一回合的文字之后，下一回合用户的话就是选择题的回答。最后一行左边是回答引用的来源（C8），右边是本轮用量。
 * memo：完成的回合属性不变，流式事件只重绘正在生成的回合（Thread 只把用得到的属性交给各回合）。
 */
const TurnView = memo(function TurnView({ turn, live, last, progress, contextLength, waiting, plans, renderPlan, drafts, answer, busy, onAnswer, dockedQuestion }: { turn: Turn; live: boolean; last: boolean; progress: { step: number; startedAt: string | null } | null; contextLength: number | null; waiting: boolean; plans: readonly PlacedPlan[]; renderPlan: ((plan: PlacedPlan, turn: Turn) => ReactNode) | undefined; drafts: ReadonlyMap<string, StewardDraftPlaylist>; answer: string | null; busy: boolean; onAnswer: ((text: string) => void) | undefined; dockedQuestion: string | null }) {
  const { renderPlaybackCard, renderDraftPlaylist } = useStewardHost();
  // 引用稳定：完成的回合 texts 不变，Answer 的 memo 才能跳过重新解析。
  const references = useMemo(() => ({ texts: turn.texts, live }), [turn.texts, live]);
  const playback = last && renderPlaybackCard !== undefined ? playbackZoneOf(turn.items) : null;
  const cut = plans.length === 0 ? turn.texts.length : Math.min(...plans.map((plan) => plan.textsBefore));
  const placed = new Set(plans.flatMap((plan) => plan.entry.plan.items.map((item) => item.call_id)));
  const narrated = narrationIndexesOf(turn, placed);
  const narration = [...narrated].map((index) => ({ index, text: turn.texts[index] ?? "" }));
  const answers = turn.texts.map((text, index) => ({ text, index })).filter(({ text, index }) => nonEmpty(text) && !narrated.has(index));
  const before = answers.filter(({ index }) => index < cut).map(({ text }) => text);
  const after = answers.filter(({ index }) => index >= cut).map(({ text }) => text);
  const running = live && turn.items.some((item) => item.status === "running");
  const cursorAt = live && !running && !waiting ? before.length + after.length - 1 : -1;
  // 还没回答、贴在输入框上方的那道题不在对话里重复。
  const questions = questionsOf(turn).filter(({ key }) => key !== dockedQuestion);
  return (
    <>
      {turn.userText === null ? null : (
        <div className={styles.ask}>
          <p>{turn.userText}</p>
        </div>
      )}
      <Steps items={turn.items} narration={narration} live={live} elapsedMs={turnElapsedMs(turn)} placed={placed} progress={live ? progress : null} waiting={live && waiting} />
      {before.map((text, index) => (
        <Answer key={index} text={text} cursor={index === cursorAt} references={references} />
      ))}
      {renderPlan === undefined ? null : plans.map((plan) => renderPlan(plan, turn))}
      {after.map((text, index) => (
        <Answer key={before.length + index} text={text} cursor={before.length + index === cursorAt} references={references} />
      ))}
      {renderDraftPlaylist === undefined ? null : draftsOfTurn(turn, drafts).map((draft) => <Fragment key={draft.key}>{renderDraftPlaylist(draft)}</Fragment>)}
      {reportsOf(turn).map(({ key, report }) => (
        <ReportCard key={key} report={report} />
      ))}
      {playback === null || renderPlaybackCard === undefined ? null : renderPlaybackCard(playback.zoneId)}
      {questions.map(({ key, question }) => (
        <QuestionCard key={key} question={question} answer={answer} busy={busy} onAnswer={onAnswer} />
      ))}
      <div className={styles.tail}>
        <Citations citations={turn.citations} />
        <TurnUsage usage={turn.usage} contextLength={contextLength} />
      </div>
    </>
  );
});

type ThreadProps = {
  view: ThreadView;
  busy: boolean;
  onContinue: () => void;
  empty?: ReactNode;
  footer?: ReactNode;
  /** 修改方案（C6）与它们所在的回合；卡片由调用方渲染。 */
  plans?: readonly PlacedPlan[];
  renderPlan?: (plan: PlacedPlan, turn: Turn) => ReactNode;
  /** 点选择题的选项：把选项文字作为下一条消息发出。 */
  onAnswer?: ((text: string) => void) | undefined;
  /** 撤回一条待并入的插话；没有时不显示撤回键。 */
  onWithdraw?: ((id: string) => void) | undefined;
  /** 正在撤回的插话：撤回键停用。 */
  withdrawing?: ReadonlySet<string>;
  /** 当前会话模型的上下文长度（算用量里的上下文占用）；不知道时为 null。 */
  contextLength?: number | null;
  /** 贴在输入框上方等回答的选择题（ask_user 的调用标识）：对话里不再显示它。 */
  dockedQuestion?: string | null;
  /** 整页宽屏：内容收进与标题行、输入框同一列（列宽由整页给出），上下边缘渐隐。面板与手机不传。 */
  wide?: boolean;
};

const noPlans: readonly PlacedPlan[] = [];
const noIds: ReadonlySet<string> = new Set();
const noDrafts: ReadonlyMap<string, StewardDraftPlaylist> = new Map();

/**
 * 对话内容：回合（较早的历史压成摘要时在分界之后标一行）、待并入的插话、最后一次运行的结束说明，以及调用方给的尾部（未配置引导等）。
 * 新内容出现时，如果原本就停在底部，跟着滚到底部；用户往上翻看时不打扰。
 */
export function Thread({ view, busy, onContinue, empty, footer, plans = noPlans, renderPlan = () => null, onAnswer, onWithdraw, withdrawing = noIds, contextLength = null, dockedQuestion = null, wide = false }: ThreadProps) {
  const m = useMessages(stewardMessages);
  const scroller = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const last = view.turns.at(-1);
  // 草稿的版本与改动要看整段对话：同一份草稿后面的版本会让前面的卡片收成一行。
  const drafts = useMemo(() => draftIndexOf(view.turns), [view.turns]);
  const plansByTurn = useMemo(() => {
    const grouped = new Map<string, PlacedPlan[]>();
    for (const plan of plans) grouped.set(plan.turnKey, [...(grouped.get(plan.turnKey) ?? []), plan]);
    return grouped;
  }, [plans]);
  const contentKey = `${view.turns.length}:${last?.items.length ?? 0}:${last?.items.filter((item) => item.status !== "running").length ?? 0}:${last?.texts.join("").length ?? 0}:${last?.citations.length ?? 0}:${view.end === null ? "" : view.end.kind}:${plans.map((plan) => `${plan.entry.plan.plan_id}:${plan.entry.phase}`).join(",")}:${view.queued.length}`;
  useEffect(() => {
    const element = scroller.current;
    if (element !== null && pinned.current) element.scrollTop = element.scrollHeight;
  }, [contentKey]);
  return (
    <div
      ref={scroller}
      className={styles.thread}
      data-wide={wide ? "" : undefined}
      onScroll={(event) => {
        const element = event.currentTarget;
        pinned.current = element.scrollHeight - element.scrollTop - element.clientHeight < 48;
      }}
    >
      <div className={styles.threadBody} {...PRIVATE_PROPS}>
        {view.turns.length === 0 && view.end === null ? empty : null}
        {view.turns.map((turn, index) => {
          const last = index === view.turns.length - 1;
          const live = view.live && last;
          const turnPlans = plansByTurn.get(turn.key) ?? noPlans;
          // 只把这个回合用得到的属性交出去：调用方每次重绘都会新建的函数与整段对话的草稿索引，不让完成的回合跟着重绘。
          return (
            <Fragment key={turn.key}>
              <TurnView
                turn={turn}
                live={live}
                last={last}
                progress={live && view.run !== null ? { step: view.run.view.step, startedAt: view.run.view.startedAt } : null}
                contextLength={contextLength}
                waiting={live && view.waiting}
                plans={turnPlans}
                renderPlan={turnPlans.length === 0 ? undefined : renderPlan}
                drafts={turn.items.some((item) => item.name === "draft_playlist") ? drafts : noDrafts}
                answer={view.turns[index + 1]?.userText ?? null}
                busy={busy}
                onAnswer={turn.items.some((item) => item.name === "ask_user") ? onAnswer : undefined}
                dockedQuestion={dockedQuestion}
              />
              {turn.key === view.compactedAfter ? (
                <p className={styles.compacted}>
                  <span>{m.summarized}</span>
                </p>
              ) : null}
            </Fragment>
          );
        })}
        {view.queued.map((entry) => (
          <QueuedMessage key={entry.id} entry={entry} pending={withdrawing.has(entry.id)} onWithdraw={onWithdraw} />
        ))}
        <Rejoining active={view.live && view.run?.reconnecting === true} />
        {view.end === null ? null : <RunEnded ended={view.end} hasSteps={(last?.items.length ?? 0) > 0} canContinue={view.canContinue && view.unfinishedPlans.size === 0} busy={busy} onContinue={onContinue} />}
        {footer}
      </div>
    </div>
  );
}

/**
 * 待并入的插话：用户的话的样子，虚线边、次要色，带“待并入”的时钟图标；左边是撤回（文字回到输入框）。
 * 并入后它成为下一个回合开头的用户的话。
 */
function QueuedMessage({ entry, pending, onWithdraw }: { entry: QueuedInput; pending: boolean; onWithdraw: ((id: string) => void) | undefined }) {
  const m = useMessages(stewardMessages);
  return (
    <div className={styles.queued}>
      {onWithdraw === undefined ? null : (
        <Button variant="icon" size="sm" icon={<Undo2 size={14} />} label={m.withdraw} tooltip={m.withdrawTip} disabled={pending} onClick={() => onWithdraw(entry.id)} />
      )}
      <p>
        <Clock3 className={styles.queuedMark} size={12} role="img" aria-label={m.queued} />
        {entry.text}
      </p>
    </div>
  );
}

/** 回答进行中连接断了、正在接回：断开超过两秒才显示，接回后消失；最后没接上时由 RunEnded 说明。 */
function Rejoining({ active }: { active: boolean }) {
  const m = useMessages(stewardMessages);
  const shown = useDelayedFlag(active, 2_000);
  if (!shown) return null;
  return (
    <p className={styles.rejoining} role="status">
      <Spinner size={14} />
      {m.reconnecting}
    </p>
  );
}
