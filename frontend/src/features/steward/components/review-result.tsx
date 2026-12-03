import { Ban, Check, ChevronDown, Clock, Hand, ShieldCheck, UserRound, Wrench, type LucideIcon } from "lucide-react";
import { createElement, useEffect, useId, useRef, useState } from "react";
import { describeFailure } from "../../../shared/api";
import { Button, Notice, StatusTag, VisuallyHidden } from "../../../shared/ui";
import { operationIdOf, type PlanDTO, type PlanItemDTO, type ReviewDecision, type ReviewItemDTO, type StewardMode } from "../api/decoders";
import { useRereviewPlan, useRevertPlanItem } from "../hooks/use-plans";
import type { PlanEntry, RevertState } from "../run/plan-store";
import type { StepItem } from "../run/reduce";
import { updateReview, type ReviewEntry, type ReviewView } from "../run/review-store";
import { planFieldLabel } from "../plan-text";
import { planItemViewOf, toolFailureOf } from "../tool-labels";
import { ChangePair, failureHintOf, ItemBody, Note, PlanCard, RevertControl, seedOf } from "./plan-card";
import { PlanOutcome } from "./plan-outcome";
import styles from "./review-result.module.css";

type ReviewResultProps = {
  conversationId: string;
  entry: PlanEntry;
  /** 会话详情里这份方案的完整内容（含审查已处理的项）；没有时用 entry.plan（运行里收到的只有等确认的项）。 */
  plan: PlanDTO;
  view: ReviewView;
  reviewState: ReviewEntry | undefined;
  /** 方案所在回合的过程条目：执行结果按调用标识从这里取。 */
  items: readonly StepItem[];
  baseSequence: number;
  busy: boolean;
  resumable: boolean;
  onContinue: () => void;
  name: string;
  /** 这个会话的对话模型：审查模型与它相同时说明独立性有限（C7 的 A8）。 */
  conversationModel: string;
  /** 会话的模式：只有 steward 模式能重新审查；确认卡片只在 assistant 模式有“不再问我”。 */
  mode: StewardMode;
};

type Tone = "done" | "ask" | "no" | "pending";
type RowStatus = { tone: Tone; label: string; detail: string | null; operationId: string | null; code?: string | null };

// 重新审查在开流前被拒绝。
const rereviewMessages: Readonly<Record<string, string>> = {
  plan_expired: "此方案已过期，无法再审查。",
  plan_not_found: "此方案已不存在。",
  conversation_busy: "此对话正在回答，请等待结束后再重新审查。",
  review_unavailable: "审查仍不可用，可以稍后重试，或自行确认。",
  review_not_applicable: "当前模式不使用审查，可以自行确认。",
  steward_disabled: "管理员已暂时停用成员的管家功能。",
};

const riskLabels: Readonly<Record<ReviewItemDTO["risk"], string | null>> = { low: null, medium: "风险中等", high: "风险高" };

/**
 * 一项现在的状态（原型的“已执行／等你确认／没有执行”）：先看实际执行的结果（过程条目），再看审查的结论与方案的状态。
 * decision 为 null：审查不可用、用户自己确认的项。
 */
function rowStatusOf(entry: PlanEntry, item: PlanItemDTO, decision: ReviewDecision | null, step: StepItem | undefined, busy: boolean): RowStatus {
  const none = { detail: null, operationId: null };
  const open = entry.phase === "pending" || entry.phase === "submitting";
  if (step?.status === "succeeded") return { tone: "done", label: "已执行", detail: null, operationId: operationIdOf(step.output) ?? item.operation_id ?? null };
  if (step?.status === "failed") return { tone: "no", label: "未执行", detail: toolFailureOf(step.errorCode), operationId: null, code: step.errorCode };
  // 审查前为送审的调用发过 tool_started：被拒绝或转人工的项在拿到工具结果、方案事件之前仍是进行中，以审查结论为准。
  if (item.decision === "escalated") return { tone: "ask", label: "转给管理员", detail: toolFailureOf("escalated_to_human"), operationId: null, code: "escalated_to_human" };
  if (item.decision === "rejected_by_review" || decision === "rejected") return { tone: "no", label: "未执行", detail: toolFailureOf("rejected_by_review"), operationId: null, code: "rejected_by_review" };
  if (decision === "needs_human_confirmation" && open) return { tone: "ask", label: "等你确认", ...none };
  if (step?.status === "running") return { tone: "pending", label: "正在执行", ...none };
  if (item.operation_id !== undefined && item.operation_id !== null) return { tone: "done", label: "已执行", detail: null, operationId: item.operation_id };
  switch (entry.phase) {
    case "superseded":
      return { tone: "no", label: "未执行", detail: "方案已作废", operationId: null };
    case "expired":
      return { tone: "no", label: "未执行", detail: "方案已过期", operationId: null };
    case "gone":
      return { tone: "no", label: "未执行", detail: "方案已失效", operationId: null };
  }
  if (decision === "approved" && busy) return { tone: "pending", label: "正在执行", ...none };
  // 批准之后、执行之前方案或证据变了：没有执行，等重新审查（或用户自己确认）。
  if (decision === "approved" && open) return { tone: "no", label: "未执行", detail: "批准后内容已更改，需要重新审查", operationId: null };
  if (open) return { tone: "ask", label: "等你确认", ...none };
  if (entry.accepted?.includes(item.id) === true) return { tone: "pending", label: busy ? "正在执行" : "尚未执行", ...none };
  return { tone: "no", label: "未执行", detail: toolFailureOf("declined_by_user"), operationId: null };
}

/** 审查意见：可以展开的一节，标题写风险（只有“风险高”用警示色）。理由原样按文字显示。 */
function Reasons({ review }: { review: ReviewItemDTO }) {
  const risk = riskLabels[review.risk];
  const reasons = review.reasons.join("；");
  if (reasons === "") return null;
  return (
    <Note
      open
      title={
        <>
          审查意见
          {risk === null ? null : (
            <span className={styles.risk} data-level={review.risk}>
              {risk}
            </span>
          )}
        </>
      }
    >
      <span>{reasons}</span>
    </Note>
  );
}

type RowProps = {
  item: PlanItemDTO;
  review: ReviewItemDTO | null;
  status: RowStatus;
  revertState: RevertState | undefined;
  onRevert: (operationId: string, key: string | null) => void;
};

/** 收起时的第二行：没有执行的原因（加审查的第一条理由），否则是第一处改动的“旧值 → 新值”。 */
function Summary({ item, review, status }: { item: PlanItemDTO; review: ReviewItemDTO | null; status: RowStatus }) {
  if (status.detail !== null) {
    const reason = review?.source === "policy" ? null : (review?.reasons[0] ?? null);
    return (
      <span className={styles.sub}>
        <span>
          <b>{status.detail}</b>
          {reason === null || reason === "" ? null : `：${reason}`}
        </span>
      </span>
    );
  }
  const change = planItemViewOf(item).changes[0];
  if (change === undefined) return null;
  return (
    <span className={styles.sub}>
      <span className={styles.field}>{planFieldLabel(change.field)}</span>
      <ChangePair before={change.before} after={change.after} />
    </span>
  );
}

/**
 * 审查结果里收成一行的项：工具图标、工具名与对象（一行，省略号），第二行是原因或改动摘要；点开看完整的改动、依据、审查意见与改法。
 * 按规则转人工的项带“规则”标签。已执行且可撤销的项右侧是撤销。
 */
function CompactRow({ item, review, status, revertState, onRevert }: RowProps) {
  const { label, icon } = planItemViewOf(item);
  const { operationId } = status;
  const hint = status.tone === "no" || status.tone === "ask" ? failureHintOf(status.code ?? null) : null;
  return (
    <li className={styles.row}>
      <details className={styles.line}>
        <summary>
          <span className={styles.icon}>{icon === null ? <Wrench size={14} aria-hidden="true" /> : createElement(icon, { size: 14, "aria-hidden": true })}</span>
          <span className={styles.title}>
            <span className={styles.tool}>{label}</span>
            <span className={styles.target}>{item.target}</span>
          </span>
          {review?.source === "policy" ? (
            <span className={styles.policy} title="按规则交给你确认，不是审查模型的判断">
              <StatusTag>规则</StatusTag>
            </span>
          ) : null}
          <ChevronDown className={styles.chevron} size={13} aria-hidden="true" />
          <Summary item={item} review={review} status={status} />
        </summary>
        <div className={styles.full}>
          <ItemBody item={item} bare outcome={false} result={hint === null ? null : <p className={styles.hint}>{hint}</p>} />
          {review === null ? null : <Reasons review={review} />}
          {item.outcome === undefined || item.outcome === null ? null : <PlanOutcome outcome={item.outcome} />}
        </div>
      </details>
      {status.tone === "done" && item.revertible && operationId !== null ? (
        <span className={styles.actions}>
          <RevertControl label={`${label} ${item.target}`} state={revertState} onRevert={(key) => onRevert(operationId, key)} />
        </span>
      ) : null}
    </li>
  );
}

type GroupKey = "ask" | "escalated" | "pending" | "done" | "no";

const groupOrder: readonly GroupKey[] = ["ask", "escalated", "pending", "done", "no"];

const groupIcons: Readonly<Record<GroupKey, LucideIcon>> = { ask: Hand, escalated: UserRound, pending: Clock, done: Check, no: Ban };

function groupOf(status: RowStatus): GroupKey {
  if (status.code === "escalated_to_human") return "escalated";
  return status.tone;
}

function groupTitle(key: GroupKey, reviewing: boolean): string {
  switch (key) {
    case "ask":
      return "等你确认";
    case "escalated":
      return "转给管理员";
    case "pending":
      return reviewing ? "审查中" : "进行中";
    case "done":
      return "已执行";
    case "no":
      return "未执行";
  }
}

/** 方案不能再处理时的说明（与修改方案卡片相同的情形）。 */
function closedNote(phase: PlanEntry["phase"], name: string): string | null {
  switch (phase) {
    case "superseded":
      return "你发送了新消息，此方案未执行。";
    case "expired":
      return `此方案已过期，无法应用。如有需要，请让${name}重新生成方案。`;
    case "gone":
      return "此方案已在其他地方处理或已失效，无法再应用。";
    default:
      return null;
  }
}

/**
 * 审查结果（C7）：标题写由哪个模型独立审查（“不包含本次对话的内容”在提示与读屏名里），与对话是同一个模型时一行警示。
 * 各项按状态分组，要你处理的在最上面：等你确认（就是确认卡片，勾选与应用在组内完成）→ 转给管理员 → 进行中 → 已执行 → 没有执行；
 * 同一项只出现一次。除等你确认外每项收成一行（原因或改动摘要），点开看完整内容；已执行且可撤销的项有“撤销”。
 * 审查不可用时整份方案没有执行，可以重新审查或自己确认。理由来自审查模型，只按文本节点渲染，不走 Markdown。
 */
export function ReviewResult({ conversationId, entry, plan, view, reviewState, items, baseSequence, busy, resumable, onContinue, name, conversationModel, mode }: ReviewResultProps) {
  const headingId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const revert = useRevertPlanItem(conversationId);
  const rereview = useRereviewPlan(conversationId);
  // 只有用户刚点了“我自己确认”时，焦点才移到展开的卡片；之后重新挂载（切换会话再回来）不抢焦点。
  const [focusConfirm, setFocusConfirm] = useState(false);
  const { phase } = entry;
  const open = phase === "pending" || phase === "submitting";
  const model = view.kind === "reviewing" ? view.model : view.review.model;
  const review = view.kind === "review" ? view.review : null;
  const unavailable = review?.status === "unavailable";
  const decisions = new Map((review?.status === "completed" ? review.items : []).map((item) => [item.item_id, item]));
  const stepOf = (item: PlanItemDTO) => items.find((step) => step.callId === item.call_id);

  // 用户在嵌入的确认卡片里提交后卡片收起：焦点移到审查结果的标题，读屏从结果开始读。
  const previous = useRef(phase);
  useEffect(() => {
    if (previous.current === "submitting" && phase === "decided") heading.current?.focus();
    previous.current = phase;
  }, [phase]);

  // 需要重新审查：审查不可用，或批准的项在执行前发现内容变了、没有执行（运行以 review_unavailable 结束）。
  const undecided = (item: PlanItemDTO) => item.decision === undefined || item.decision === "pending";
  const stale = !busy && review?.status === "completed" && plan.items.some((item) => undecided(item) && decisions.get(item.id)?.decision === "approved");
  const needsReview = unavailable || stale;
  const manual = reviewState?.manual === true;
  // 等用户决定的项：需要重新审查而用户选了自己确认时是全部还没处理的项，否则是审查转给用户的项。
  const confirmable = plan.items.filter((item) => undecided(item) && (needsReview ? manual : decisions.get(item.id)?.decision === "needs_human_confirmation"));
  const showConfirm = open && view.kind === "review" && confirmable.length > 0;
  const confirmEntry: PlanEntry = { ...entry, plan: { ...entry.plan, items: confirmable } };

  // 审查完成时按审查的项列出（方案里有、审查里也有的）；审查中与不可用时列出方案的全部项。
  const rows = review?.status === "completed" ? plan.items.filter((item) => decisions.has(item.id)) : plan.items;
  const note = closedNote(phase, name);
  const failure = reviewState?.failure ?? null;
  const refusal = failure === null ? null : describeFailure(failure, { context: "write", messages: rereviewMessages });

  const onRereview = async () => {
    if (await rereview(entry, seedOf(entry, items), baseSequence)) heading.current?.focus();
  };

  const statusOf = (item: PlanItemDTO): RowStatus => {
    if (view.kind === "reviewing") return { tone: "pending", label: "审查中", detail: null, operationId: null };
    return rowStatusOf(entry, item, decisions.get(item.id)?.decision ?? null, stepOf(item), busy);
  };
  const confirmIds = new Set(showConfirm ? confirmable.map((item) => item.id) : []);
  const groups = new Map<GroupKey, PlanItemDTO[]>();
  for (const item of rows) {
    if (confirmIds.has(item.id)) continue;
    const key = groupOf(statusOf(item));
    groups.set(key, [...(groups.get(key) ?? []), item]);
  }

  return (
    <section className={styles.review} aria-labelledby={headingId} data-awaiting={showConfirm ? "" : undefined}>
      <header className={styles.head}>
        <h3 id={headingId} ref={heading} tabIndex={-1}>
          <ShieldCheck className={styles.headIcon} size={15} aria-hidden="true" />
          审查结果
        </h3>
        <span className={styles.meta} title="不包含本次对话的内容">
          由 {model} 独立审查<VisuallyHidden>，不包含本次对话的内容</VisuallyHidden>
        </span>
        {model === conversationModel ? <span className={styles.same}>与对话使用同一个模型，独立性有限；可以在设置中另选审查模型。</span> : null}
      </header>
      {view.kind === "reviewing" ? (
        <p className={styles.state} role="status">
          审查中…
        </p>
      ) : unavailable ? (
        <p className={styles.state} role="status">
          审查不可用，此方案中的任何修改都未执行。
        </p>
      ) : null}
      {showConfirm ? (
        <div className={styles.group}>
          <PlanCard
            conversationId={conversationId}
            entry={confirmEntry}
            items={items}
            baseSequence={baseSequence}
            busy={busy}
            resumable={false}
            onContinue={onContinue}
            name={name}
            title="等你确认"
            ruleItemIds={new Set(confirmable.filter((item) => decisions.get(item.id)?.source === "policy").map((item) => item.id))}
            variant="embedded"
            focusOnMount={focusConfirm}
            autoApprove={mode === "assistant"}
          />
        </div>
      ) : null}
      {groupOrder.map((key) => {
        const members = groups.get(key);
        if (members === undefined) return null;
        const Icon = groupIcons[key];
        return (
          <section key={key} className={styles.group} aria-label={groupTitle(key, view.kind === "reviewing")}>
            <h4 className={styles.groupHead} data-group={key}>
              <Icon size={13} aria-hidden="true" />
              {groupTitle(key, view.kind === "reviewing")}
              <span className={styles.count}>{members.length}</span>
            </h4>
            <ul className={styles.rows}>
              {members.map((item) => (
                <CompactRow
                  key={item.id}
                  item={item}
                  review={decisions.get(item.id) ?? null}
                  status={statusOf(item)}
                  revertState={entry.reverts.get(item.id)}
                  onRevert={(operationId, key) => void revert(entry.plan, item.id, operationId, key)}
                />
              ))}
            </ul>
          </section>
        );
      })}
      {needsReview && open && !manual ? (
        <footer className={styles.foot}>
          {failure === null || refusal === null ? null : (
            <Notice tone={failure.kind === "http" && failure.status === 409 ? "warning" : "error"} requestId={refusal.requestId}>
              {refusal.message}
            </Notice>
          )}
          <p className={styles.note}>
            {stale ? "批准后内容已更改，已批准的项未执行。" : ""}
            {mode === "steward" ? "可以重新审查，或自行逐项确认。" : "可以自行逐项确认。"}
          </p>
          <div className={styles.buttons}>
            <Button
              disabled={busy || reviewState?.submitting === true}
              onClick={() => {
                setFocusConfirm(true);
                updateReview(conversationId, entry.plan.plan_id, () => ({ manual: true, failure: null }));
              }}
            >
              自行确认
            </Button>
            {mode === "steward" ? (
              <Button variant="primary" busy={reviewState?.submitting === true} disabled={busy} onClick={() => void onRereview()}>
                {reviewState?.submitting === true ? "正在提交…" : "重新审查"}
              </Button>
            ) : null}
          </div>
        </footer>
      ) : null}
      {phase === "decided" && resumable ? (
        <footer className={styles.foot}>
          <p className={styles.note}>回答已在此处停止，部分已确认的修改尚未执行。点击“继续”以继续执行；发送新消息不会执行这些修改，它们将记为未执行。</p>
          <div className={styles.buttons}>
            <Button variant="primary" onClick={onContinue}>
              继续
            </Button>
          </div>
        </footer>
      ) : null}
      {note === null ? null : (
        <footer className={styles.foot}>
          <p className={styles.note} role="status">
            {note}
          </p>
        </footer>
      )}
    </section>
  );
}
