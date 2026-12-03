import { Clock3, LoaderCircle, Undo2 } from "lucide-react";
import { Fragment, useEffect, useRef, type ReactNode } from "react";
import { useDelayedFlag } from "../../../shared/lib/use-delayed-flag";
import { useTooltip } from "../../../shared/ui";
import { useStewardHost } from "../context/host";
import { turnElapsedMs, type QueuedInput, type StepItem, type Turn } from "../run/reduce";
import type { PlacedPlan } from "../hooks/use-plans";
import type { ThreadView } from "../hooks/use-run";
import { Answer } from "./answer";
import { QuestionCard, questionOf } from "./question-card";
import { RunEnded } from "./run-ended";
import { Citations } from "./sources";
import { RunProgress, Steps } from "./steps";
import { TurnUsage } from "./turn-usage";
import styles from "./thread.module.css";

const nonEmpty = (text: string) => text.trim() !== "";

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
 * 一个回合：用户的话（右侧浅底），过程，然后按顺序是各步的文字（中间步骤说的话与最终回答）。
 * 有修改方案时，方案卡片排在提出它的那一步的文字之后，确认之后的回答接在卡片下面。管家的选择题（ask_user）排在这一回合的文字之后，
 * 下一回合用户的话就是回答。回答引用的来源（C8）列在这一回合的回答下面。
 */
function TurnView({ turn, live, last, progress, contextLength, waiting, plans, renderPlan, answer, busy, onAnswer }: { turn: Turn; live: boolean; last: boolean; progress: { step: number; startedAt: string | null } | null; contextLength: number | null; waiting: boolean; plans: readonly PlacedPlan[]; renderPlan: (plan: PlacedPlan, turn: Turn) => ReactNode; answer: string | null; busy: boolean; onAnswer: ((text: string) => void) | undefined }) {
  const { renderPlaybackCard } = useStewardHost();
  const references = { texts: turn.texts, live };
  const playback = last && renderPlaybackCard !== undefined ? playbackZoneOf(turn.items) : null;
  const cut = plans.length === 0 ? turn.texts.length : Math.min(...plans.map((plan) => plan.textsBefore));
  const before = turn.texts.slice(0, cut).filter(nonEmpty);
  const after = turn.texts.slice(cut).filter(nonEmpty);
  const running = live && turn.items.some((item) => item.status === "running");
  const cursorAt = live && !running && !waiting ? before.length + after.length - 1 : -1;
  const questions = turn.items.flatMap((item) => {
    const question = item.name === "ask_user" && item.status === "succeeded" ? questionOf(item.input) : null;
    return question === null ? [] : [{ key: item.callId, question }];
  });
  return (
    <>
      {turn.userText === null ? null : (
        <div className={styles.ask}>
          <p>{turn.userText}</p>
        </div>
      )}
      {live && progress !== null ? <RunProgress step={progress.step} startedAt={progress.startedAt} /> : null}
      <Steps items={turn.items} live={live} elapsedMs={turnElapsedMs(turn)} />
      {before.map((text, index) => (
        <Answer key={index} text={text} cursor={index === cursorAt} references={references} />
      ))}
      {plans.map((plan) => renderPlan(plan, turn))}
      {after.map((text, index) => (
        <Answer key={before.length + index} text={text} cursor={before.length + index === cursorAt} references={references} />
      ))}
      {playback === null || renderPlaybackCard === undefined ? null : renderPlaybackCard(playback.zoneId)}
      {questions.map(({ key, question }) => (
        <QuestionCard key={key} question={question} answer={answer} busy={busy} onAnswer={onAnswer} />
      ))}
      <Citations citations={turn.citations} />
      <TurnUsage usage={turn.usage} contextLength={contextLength} />
      {/* 刚开始、或这一步的工具都执行完了，在等模型的下一段输出。 */}
      {live && waiting ? <p className={styles.thinking}>正在想…</p> : null}
    </>
  );
}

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
};

const noPlans: readonly PlacedPlan[] = [];
const noIds: ReadonlySet<string> = new Set();

/**
 * 对话内容：回合（较早的历史压成摘要时在分界之后标一行）、待并入的插话、最后一次运行的结束说明，以及调用方给的尾部（未配置引导等）。
 * 新内容出现时，如果原本就停在底部，跟着滚到底部；用户往上翻看时不打扰。
 */
export function Thread({ view, busy, onContinue, empty, footer, plans = noPlans, renderPlan = () => null, onAnswer, onWithdraw, withdrawing = noIds, contextLength = null }: ThreadProps) {
  const scroller = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const last = view.turns.at(-1);
  const contentKey = `${view.turns.length}:${last?.items.length ?? 0}:${last?.items.filter((item) => item.status !== "running").length ?? 0}:${last?.texts.join("").length ?? 0}:${last?.citations.length ?? 0}:${view.end === null ? "" : view.end.kind}:${plans.map((plan) => `${plan.entry.plan.plan_id}:${plan.entry.phase}`).join(",")}:${view.queued.length}`;
  useEffect(() => {
    const element = scroller.current;
    if (element !== null && pinned.current) element.scrollTop = element.scrollHeight;
  }, [contentKey]);
  return (
    <div
      ref={scroller}
      className={styles.thread}
      onScroll={(event) => {
        const element = event.currentTarget;
        pinned.current = element.scrollHeight - element.scrollTop - element.clientHeight < 48;
      }}
    >
      <div className={styles.threadBody}>
        {view.turns.length === 0 && view.end === null ? empty : null}
        {view.turns.map((turn, index) => (
          <Fragment key={turn.key}>
            <TurnView
              turn={turn}
              live={view.live && index === view.turns.length - 1}
              last={index === view.turns.length - 1}
              progress={view.run === null ? null : { step: view.run.view.step, startedAt: view.run.view.startedAt }}
              contextLength={contextLength}
              waiting={view.waiting}
              plans={plans.filter((plan) => plan.turnKey === turn.key)}
              renderPlan={renderPlan}
              answer={view.turns[index + 1]?.userText ?? null}
              busy={busy}
              onAnswer={onAnswer}
            />
            {turn.key === view.compactedAfter ? (
              <p className={styles.compacted}>
                <span>管家已将部分对话整理为摘要</span>
              </p>
            ) : null}
          </Fragment>
        ))}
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
  const tip = useTooltip("撤回到输入框");
  return (
    <div className={styles.queued}>
      {onWithdraw === undefined ? null : (
        <>
          <button type="button" className={styles.withdraw} aria-label="撤回" disabled={pending} onClick={() => onWithdraw(entry.id)} {...tip.triggerProps}>
            <Undo2 size={14} aria-hidden="true" />
          </button>
          {tip.tooltip}
        </>
      )}
      <p>
        <Clock3 className={styles.queuedMark} size={12} role="img" aria-label="待并入" />
        {entry.text}
      </p>
    </div>
  );
}

/** 回答进行中连接断了、正在接回：断开超过两秒才显示，接回后消失；最后没接上时由 RunEnded 说明。 */
function Rejoining({ active }: { active: boolean }) {
  const shown = useDelayedFlag(active, 2_000);
  if (!shown) return null;
  return (
    <p className={styles.rejoining} role="status">
      <LoaderCircle className={styles.spin} size={14} aria-hidden="true" />
      连接断了，正在接回
    </p>
  );
}
