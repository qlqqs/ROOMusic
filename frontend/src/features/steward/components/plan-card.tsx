import { ArrowRight, Ban, Check, ChevronRight, Clock, FolderOpen, Globe, Hand, ListChecks, Lock, type LucideIcon, Minus } from "lucide-react";
import { createElement, type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { type ApiFailure, describeFailure, isOutcomeUncertain } from "../../../shared/api";
import { Button, Notice, StatusTag, TextField, VisuallyHidden } from "../../../shared/ui";
import { operationIdOf, type PlanBasisDTO, type PlanItemDTO } from "../api/decoders";
import { type DiffSegment, diffText, emptyValue } from "../diff-text";
import { useDecidePlan, useRevertPlanItem } from "../hooks/use-plans";
import { basisSourceLabel, planFieldLabel, planValueText } from "../plan-text";
import { autoApprovableTools, missingUserFields, type PlanEntry, type RevertState, updatePlan, type UserValues } from "../run/plan-store";
import type { StepItem } from "../run/reduce";
import { planItemViewOf, toolFailureOf, toolLabelOf } from "../tool-labels";
import styles from "./plan-card.module.css";
import { PlanOutcome } from "./plan-outcome";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type PlanCardProps = {
  conversationId: string;
  entry: PlanEntry;
  /** 方案所在回合的过程条目：执行结果按调用标识从这里取。 */
  items: readonly StepItem[];
  /** 已落库的最后一条消息的序号（确认之后的运行从这里接着显示）。 */
  baseSequence: number;
  /** 这个会话正在回答：不能提交；已接受、还没有结果的项是“正在执行”。 */
  busy: boolean;
  /** 已确认、有接受的项还没执行完（运行被停止或服务重启后）：卡片给出“继续”。 */
  resumable: boolean;
  onContinue: () => void;
  /** 管家的名字。 */
  name: string;
  /** 卡片标题；审查结果里转给用户确认的部分用“等你确认”（C7）。 */
  title?: string;
  /** 按规则转给你确认的项（审查结果给出），右上角带“规则”标签。 */
  ruleItemIds?: ReadonlySet<string>;
  /** card：独立的卡片（外框与标题）；embedded：审查结果里“等你确认”一组，标题是组头，不画外框。 */
  variant?: "card" | "embedded";
  /** 出现时把焦点移到标题（审查不可用后用户选了“我自己确认”）。 */
  focusOnMount?: boolean;
  /** 显示“这次对话里不再问我”：只有 assistant 模式；steward 模式的确认不接受免确认工具（C7）。 */
  autoApprove?: boolean;
};

// 确认请求在开流前被拒绝（设计“方案与挂起”第 4 步的校验顺序）。
const decisionMessages: Readonly<Record<string, string>> = {
  get plan_digest_mismatch() { return messagesFor(stewardMessages).dmDigest; },
  get plan_expired() { return messagesFor(stewardMessages).dmExpired; },
  get plan_not_found() { return messagesFor(stewardMessages).dmNotFound; },
  get conversation_busy() { return messagesFor(stewardMessages).dmBusy; },
  get steward_disabled() { return messagesFor(stewardMessages).dmDisabled; },
};

export const revertMessages: Readonly<Record<string, string>> = {
  get revert_conflict() { return messagesFor(stewardMessages).rmConflict; },
  get already_reverted() { return messagesFor(stewardMessages).rmAlready; },
  get not_revertible() { return messagesFor(stewardMessages).rmNot; },
};

/** 头部右侧的一句话：几项、能不能撤销，或方案现在的状态。 */
function metaOf(entry: PlanEntry): string {
  const m = messagesFor(stewardMessages);
  const { items } = entry.plan;
  switch (entry.phase) {
    case "pending":
    case "submitting": {
      const fixed = items.filter((item) => !item.revertible).length;
      if (fixed === 0) return m.metaAllRevertible(items.length);
      if (fixed === items.length) return m.metaNoneRevertible(items.length);
      return m.metaSomeFixed(items.length, fixed);
    }
    case "decided":
      return entry.accepted === null || entry.accepted.length === 0 ? m.noChanges : m.applied(entry.accepted.length);
    case "superseded":
      return m.superseded;
    case "expired":
      return m.expired;
    case "gone":
      return m.gone;
  }
}

type Outcome = { tone: "done" | "pending" | "skipped" | "failed"; label: string; reason: string | null; operationId: string | null };

/**
 * 一项的结果：作废的是未执行；已决定的看过程里对应条目的状态。还没有结果时：没接受的是“未选”，接受了的在回答中是“正在执行”，
 * 不在回答中（停止或服务重启之后）是“还没执行”。
 */
function outcomeOf(entry: PlanEntry, item: PlanItemDTO, step: StepItem | undefined, busy: boolean): Outcome {
  const m = messagesFor(stewardMessages);
  const plain = (tone: Outcome["tone"], label: string, reason: string | null = null): Outcome => ({ tone, label, reason, operationId: null });
  if (entry.phase === "superseded") return plain("skipped", m.notRun, m.planSuperseded);
  const accepted = entry.accepted?.includes(item.id) === true;
  switch (step?.status) {
    case "succeeded":
      return { tone: "done", label: m.ran, reason: null, operationId: operationIdOf(step.output) ?? item.operation_id ?? null };
    case "failed":
      if (step.errorCode === "declined_by_user") return plain("skipped", m.notChosen);
      if (step.errorCode === "not_executed") return plain("skipped", m.notRun);
      return plain("failed", m.notRun, toolFailureOf(step.errorCode));
    case "running":
      return plain("pending", m.running);
    default:
      if (!accepted) return plain("skipped", m.notChosen);
      return plain("pending", busy ? m.running : m.notYetRun);
  }
}

// 核对状态的值写成标签：未核对灰色，已核对绿色（与后端预览的写法一致）。
// 后端按账号语言写核对状态：中文与英文两套取值都认。
const reviewTones: Readonly<Record<string, "muted" | "done">> = { 未核对: "muted", 已核对: "done", "Not reviewed": "muted", Reviewed: "done" };

/** 值的片段：改动的字包在 mark 里（旧值深一档红、新值深一档绿）。 */
function Segments({ segments }: { segments: readonly DiffSegment[] }) {
  return segments.map((segment, index) => (segment.changed ? <mark key={index}>{segment.text}</mark> : segment.text));
}

/**
 * 一个旧值或新值：旧值浅红底、新值浅绿底，按字比对出的改动片段深一档；“（空）”不加底色；核对状态是标签。
 * 值来自曲库，只按文本节点渲染。
 */
function ChangeValue({ text, side, segments }: { text: string; side: "del" | "ins"; segments: readonly DiffSegment[] | null }) {
  const tone = reviewTones[text];
  if (tone !== undefined) {
    return (
      <span className={styles.state} data-tone={tone}>
        {text}
      </span>
    );
  }
  if (text === emptyValue()) return <span className={styles.empty}>{text}</span>;
  return (
    <span className={styles.value} data-side={side}>
      {segments === null ? text : <Segments segments={segments} />}
    </span>
  );
}

/** 一处改动的旧值与新值（含读屏的“原来”“改为”）；审查结果收成一行时也用它。 */
export function ChangePair({ before, after }: { before: unknown; after: unknown }) {
  const m = useMessages(stewardMessages);
  const old = planValueText(before);
  const next = planValueText(after);
  const diff = diffText(old, next);
  return (
    <>
      <del className={styles.side}>
        <VisuallyHidden>{m.before}</VisuallyHidden>
        <ChangeValue text={old} side="del" segments={diff?.before ?? null} />
      </del>
      <span className={styles.next}>
        <ArrowRight className={styles.arrow} size={13} aria-hidden="true" />
        <ins className={styles.side}>
          <VisuallyHidden>{m.after}</VisuallyHidden>
          <ChangeValue text={next} side="ins" segments={diff?.after ?? null} />
        </ins>
      </span>
    </>
  );
}

/**
 * 字段的旧值与新值，一项一行：窄卡片里字段名在左、“旧值 → 新值”在右（短值同行，长值换行）；
 * 宽卡片（≥520px）里字段、旧值、新值三列对齐。读屏听到“原来”“改为”。
 */
function Changes({ changes }: { changes: PlanItemDTO["changes"] }) {
  if (changes.length === 0) return null;
  return (
    <dl className={styles.changes}>
      {changes.map((change, index) => (
        <div key={index} className={styles.change}>
          <dt>{planFieldLabel(change.field)}</dt>
          <dd>
            <ChangePair before={change.before} after={change.after} />
          </dd>
        </div>
      ))}
    </dl>
  );
}

/** 接口工具的参数：名称在左、值在右，不是改动，没有箭头。值是后端译好的文字，来自曲库或模型，只按文本节点渲染。 */
function Params({ params }: { params: readonly { label: string; value: string }[] }) {
  if (params.length === 0) return null;
  return (
    <dl className={styles.changes}>
      {params.map((param, index) => (
        <div key={index} className={styles.change}>
          <dt>{param.label}</dt>
          <dd>{param.value}</dd>
        </div>
      ))}
    </dl>
  );
}

/** 可以展开的一段说明（依据、审查意见）：标题一行，正文是模型写的原文，只按文本节点渲染。 */
export function Note({ title, children, open = false, tone }: { title: ReactNode; children: ReactNode; open?: boolean; tone?: "risk" }) {
  return (
    <details className={styles.fold} open={open} data-tone={tone}>
      <summary>
        <ChevronRight className={styles.chevron} size={13} aria-hidden="true" />
        {title}
      </summary>
      <div className={styles.foldBody}>{children}</div>
    </details>
  );
}

const basisIcons: Readonly<Record<PlanBasisDTO["source"], readonly LucideIcon[]>> = {
  local: [FolderOpen],
  external: [Globe],
  mixed: [FolderOpen, Globe],
};

/**
 * 依据：来源图标（文件夹是本地证据，地球是外部资料，两者都有时两个图标）加一段话，最多两行；超出时末尾“展开”。
 * 正文是模型写的原文，只按文本节点渲染。
 */
export function Basis({ basis }: { basis: PlanBasisDTO }) {
  const m = useMessages(stewardMessages);
  const ref = useRef<HTMLParagraphElement>(null);
  const [expanded, setExpanded] = useState(false);
  const [overflowing, setOverflowing] = useState(false);
  useLayoutEffect(() => {
    const element = ref.current;
    if (element === null || expanded) return;
    const measure = () => setOverflowing(element.scrollHeight > element.clientHeight + 1);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [basis.note, expanded]);
  const source = basisSourceLabel(basis.source);
  return (
    <div className={styles.basis}>
      <span className={styles.basisIcons} title={source}>
        {basisIcons[basis.source].map((Icon, index) => (
          <Icon key={index} size={12} aria-hidden="true" />
        ))}
        <VisuallyHidden>{m.basisFrom(source)}</VisuallyHidden>
      </span>
      <p ref={ref} className={styles.basisText} data-expanded={expanded ? "" : undefined}>
        {basis.note}
      </p>
      {overflowing || expanded ? (
        <button type="button" className={styles.more} aria-expanded={expanded} onClick={() => setExpanded((value) => !value)}>
          {expanded ? m.collapse : m.expand}
        </button>
      ) : null}
    </div>
  );
}

/**
 * 一项修改：第一行是要做的事（工具名；接口工具是图标加一句动作），下面一行是对象（专辑、曲目或艺人）；再下面是改动（旧值 → 新值）、
 * 接口工具的参数（名称与值）与理由正文，最后是依据（一两行，长了可以展开）。右上角是“不可撤销”“需要你本人确认”的锁形标签。
 * 给了 labelFor 时前两行是勾选框的 label，读屏名是“工具名 对象”。rule：按规则转给你确认的项（审查结果的确认组），右上角加“规则”标签。bare：不画第一行（审查结果收成一行的项展开后，名字已在摘要行）。
 * result：没有执行的原因与怎么办，排在改动之后、依据之前（先看结论，再看依据）。
 * outcome：在依据之后画改法（PlanOutcome）；审查结果的行传 false，自己排在审查意见之后。
 */
export function ItemBody({ item, labelFor, result, outcome = true, bare = false, rule = false }: { item: PlanItemDTO; labelFor?: string; result?: ReactNode; outcome?: boolean; bare?: boolean; rule?: boolean }) {
  const m = useMessages(stewardMessages);
  const { label, icon, changes, params } = planItemViewOf(item);
  const what = (
    <>
      <span className={styles.tool}>
        {icon === null ? null : createElement(icon, { className: styles.toolIcon, size: 14, "aria-hidden": true })}
        {label}
      </span>{" "}
      <span className={styles.target}>{item.target}</span>
    </>
  );
  return (
    <div className={styles.body}>
      {bare ? null : <div className={styles.what}>
        {labelFor === undefined ? <span className={styles.whatText}>{what}</span> : <label htmlFor={labelFor} className={styles.whatText}>{what}</label>}
        {item.revertible && item.sensitive !== true && !rule ? null : (
          <span className={styles.tags}>
            {rule ? (
              <span title={m.ruleTip}>
                <StatusTag>{m.rule}</StatusTag>
              </span>
            ) : null}
            {item.revertible ? null : <StatusTag icon={<Lock size={11} />}>{m.irreversible}</StatusTag>}
            {item.sensitive === true ? <StatusTag icon={<Lock size={11} />}>{m.needsYou}</StatusTag> : null}
          </span>
        )}
      </div>}
      <Changes changes={changes} />
      <Params params={params} />
      {item.statement === undefined || item.statement === "" ? null : <p className={styles.statement}>{item.statement}</p>}
      {result}
      {item.basis === undefined || item.basis === null ? null : <Basis basis={item.basis} />}
      {outcome && item.outcome !== undefined && item.outcome !== null ? <PlanOutcome outcome={item.outcome} /> : null}
    </div>
  );
}

/** 接口工具要用户本人填写的字段（密钥、密码等）：值只在卡片的状态里，不经过模型、不保存。 */
function UserFields({ item, values, disabled, onChange }: { item: PlanItemDTO; values: Readonly<Record<string, string>>; disabled: boolean; onChange: (name: string, value: string) => void }) {
  const m = useMessages(stewardMessages);
  const fields = item.user_fields ?? [];
  if (fields.length === 0) return null;
  return (
    <div className={styles.fields}>
      {fields.map((field) => (
        <TextField
          key={field.name}
          label={field.label}
          type={field.secret ? "password" : "text"}
          autoComplete={field.secret ? "new-password" : "off"}
          spellCheck={false}
          value={values[field.name] ?? ""}
          {...(field.optional === true ? { description: m.keepOriginal } : { required: true })}
          disabled={disabled}
          onChange={(event) => onChange(field.name, event.target.value)}
        />
      ))}
    </div>
  );
}

type PendingItemProps = {
  rule: boolean;
  conversationId: string;
  entry: PlanEntry;
  item: PlanItemDTO;
  disabled: boolean;
  values: Readonly<Record<string, string>>;
  onValue: (name: string, value: string) => void;
};

function PendingItem({ rule, conversationId, entry, item, disabled, values, onValue }: PendingItemProps) {
  const id = useId();
  return (
    <li className={styles.item}>
      <input
        id={id}
        type="checkbox"
        checked={entry.selected.has(item.id)}
        disabled={disabled}
        onChange={(event) => {
          const checked = event.target.checked;
          updatePlan(conversationId, entry.plan, (current) => {
            const selected = new Set(current.selected);
            if (checked) selected.add(item.id);
            else selected.delete(item.id);
            return { selected };
          });
        }}
      />
      <div className={styles.body}>
        <ItemBody item={item} labelFor={id} rule={rule} />
        <UserFields item={item} values={values} disabled={disabled} onChange={onValue} />
      </div>
    </li>
  );
}

export function RevertControl({ label, state, onRevert }: { label: string; state: RevertState | undefined; onRevert: (key: string | null) => void }) {
  const m = useMessages(stewardMessages);
  if (state?.status === "done") return <span>{m.undone}</span>;
  if (state?.status === "pending") {
    return (
      <Button busy>
        {m.undoing}<VisuallyHidden>{m.parenHidden(label)}</VisuallyHidden>
      </Button>
    );
  }
  if (state?.status === "failed") {
    const uncertain = isOutcomeUncertain(state.failure);
    return (
      <>
        <span role="alert">{describeFailure(state.failure, { context: "write", messages: revertMessages }).message}</span>
        {uncertain ? (
          <Button onClick={() => onRevert(state.key)}>
            {m.retryUndo}<VisuallyHidden>{m.parenHidden(label)}</VisuallyHidden>
          </Button>
        ) : null}
      </>
    );
  }
  return (
    <Button onClick={() => onRevert(null)}>
      {m.undo}<VisuallyHidden>{m.parenHidden(label)}</VisuallyHidden>
    </Button>
  );
}

/** 没有执行时下一步怎么办（按错误码）；没有登记的只写原因。 */
const failureHints: Readonly<Record<string, string>> = {
  get revision_conflict() { return messagesFor(stewardMessages).fhConflict; },
  get issue_changed() { return messagesFor(stewardMessages).fhIssueChanged; },
  get escalated_to_human() { return messagesFor(stewardMessages).fhEscalated; },
  get review_unavailable() { return messagesFor(stewardMessages).fhReview; },
  get user_values_expired() { return messagesFor(stewardMessages).fhExpired; },
};

export function failureHintOf(code: string | null): string | null {
  return code === null ? null : (failureHints[code] ?? null);
}

const outcomeIcons: Readonly<Record<Outcome["tone"], LucideIcon>> = { done: Check, pending: Clock, skipped: Minus, failed: Ban };

/** 结果一行：左边是状态（图标与一两个字），中间是这一项，右边是撤销；没执行时状态下面写原因，正文下面写怎么办。 */
export function OutcomeStatus({ tone, label }: { tone: Outcome["tone"]; label: string }) {
  const Icon = outcomeIcons[tone];
  return (
    <span className={styles.status} data-tone={tone}>
      <Icon size={14} aria-hidden="true" />
      {label}
    </span>
  );
}

type ResultItemProps = { entry: PlanEntry; item: PlanItemDTO; step: StepItem | undefined; busy: boolean; onRevert: (operationId: string, key: string | null) => void };

function ResultItem({ entry, item, step, busy, onRevert }: ResultItemProps) {
  const showOutcome = entry.phase === "decided" || entry.phase === "superseded";
  const outcome = showOutcome ? outcomeOf(entry, item, step, busy) : null;
  const operationId = outcome?.operationId ?? null;
  const hint = outcome?.tone === "failed" ? failureHintOf(step?.errorCode ?? null) : null;
  return (
    <li className={styles.item} data-static="" data-outcome={outcome === null ? undefined : ""}>
      {outcome === null ? null : <OutcomeStatus tone={outcome.tone} label={outcome.label} />}
      <div className={styles.body}>
        <ItemBody
          item={item}
          result={
            outcome?.reason === undefined || outcome.reason === null ? null : (
              <p className={styles.failure} data-tone={outcome.tone}>
                {outcome.reason}
                {hint === null ? null : <span className={styles.hint}>{hint}</span>}
              </p>
            )
          }
        />
      </div>
      {outcome === null ? null : (
        <span className={styles.actions}>
          {item.revertible && operationId !== null ? (
            <RevertControl label={`${planItemViewOf(item).label} ${item.target}`} state={entry.reverts.get(item.id)} onRevert={(key) => onRevert(operationId, key)} />
          ) : null}
        </span>
      )}
    </li>
  );
}

/** 确认请求在开流前被拒绝的说明：摘要不一致、对话正忙是提醒，其余是错误。 */
function DecisionFailure({ failure }: { failure: ApiFailure }) {
  const { message, requestId } = describeFailure(failure, { context: "write", messages: decisionMessages });
  return (
    <Notice tone={failure.kind === "http" && failure.status === 409 ? "warning" : "error"} requestId={requestId}>
      {message}
    </Notice>
  );
}

/** 方案项对应的过程条目（等待确认的），作为确认或重新审查的运行的初始条目；过程里没有时按方案项补上。 */
export function seedOf(entry: PlanEntry, items: readonly StepItem[]): StepItem[] {
  return entry.plan.items.map(
    (item) =>
      items.find((step) => step.callId === item.call_id) ?? {
        callId: item.call_id,
        name: item.tool,
        input: null,
        status: "awaiting_confirmation",
        output: null,
        errorCode: null,
        durationMs: null,
        executed: false,
        textsBefore: 0,
      },
  );
}

/**
 * 修改方案（C6）：等待决定时逐项勾选（默认全选），“应用 N 项修改”（没有勾选时停用）或“不修改”；方案里全部可以撤销的工具各有一个
 * “这次对话里不再问我”，不可撤销的修改每次都要确认。决定之后变成结果列表（已执行、失败原因、未选、未执行），已执行且可撤销的项可以撤销；
 * 有接受的项还没执行完（停止或服务重启之后）时给出“继续”，发新消息不会执行它们。作废、过期与已失效的方案只列出内容，不能再应用。
 * 目标名、旧值新值与依据都来自曲库或模型，只按文本节点渲染。
 */
export function PlanCard({ conversationId, entry, items, baseSequence, busy, resumable, onContinue, name, title: titleProp, ruleItemIds, variant = "card", focusOnMount = false, autoApprove = true }: PlanCardProps) {
  const m = useMessages(stewardMessages);
  const title = titleProp ?? m.planTitle;
  const headingId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const decide = useDecidePlan(conversationId);
  const revert = useRevertPlanItem(conversationId);
  const { plan, phase } = entry;
  const editable = phase === "pending" || phase === "submitting";
  const submitting = phase === "submitting";
  const selectedIds = plan.items.filter((item) => entry.selected.has(item.id)).map((item) => item.id);
  const count = selectedIds.length;
  const tools = autoApprove ? autoApprovableTools(plan) : [];
  const [userValues, setUserValues] = useState<UserValues>({});
  const missing = missingUserFields(plan, selectedIds, userValues);
  const setValue = (itemId: string) => (name: string, value: string) => setUserValues((current) => ({ ...current, [itemId]: { ...current[itemId], [name]: value } }));

  // 提交后按钮消失：焦点移到卡片标题，读屏从结果开始读。
  useEffect(() => {
    if (focusOnMount) heading.current?.focus();
  }, [focusOnMount]);
  const previous = useRef(phase);
  useEffect(() => {
    if (previous.current === "submitting" && phase === "decided") heading.current?.focus();
    previous.current = phase;
  }, [phase]);

  const submit = (accepted: readonly string[]) => {
    if (busy || submitting) return;
    void decide(entry, accepted, seedOf(entry, items), baseSequence, autoApprove, userValues);
    // 填写的值随这次请求发出，卡片里不再保留。
    setUserValues({});
  };

  return (
    <section className={styles.plan} aria-labelledby={headingId} data-variant={variant} data-awaiting={editable ? "" : undefined}>
      {variant === "embedded" ? (
        <header className={styles.groupHead}>
          <h4 id={headingId} ref={heading} tabIndex={-1}>
            <Hand size={13} aria-hidden="true" />
            {title}
          </h4>
          <span className={styles.count}>{plan.items.length}</span>
        </header>
      ) : (
        <header className={styles.head}>
          <h3 id={headingId} ref={heading} tabIndex={-1}>
            <ListChecks className={styles.headIcon} size={15} aria-hidden="true" />
            {title}
          </h3>
          <span className={styles.meta}>{metaOf(entry)}</span>
        </header>
      )}
      <ul className={styles.items}>
        {plan.items.map((item) =>
          editable ? (
            <PendingItem
              key={item.id}
              rule={ruleItemIds?.has(item.id) === true}
              conversationId={conversationId}
              entry={entry}
              item={item}
              disabled={submitting}
              values={userValues[item.id] ?? {}}
              onValue={setValue(item.id)}
            />
          ) : (
            <ResultItem
              key={item.id}
              entry={entry}
              item={item}
              step={items.find((step) => step.callId === item.call_id)}
              busy={busy}
              onRevert={(operationId, key) => void revert(plan, item.id, operationId, key)}
            />
          ),
        )}
      </ul>
      {editable ? (
        <footer className={styles.foot}>
          {entry.failure === null ? null : (
            <DecisionFailure failure={entry.failure} />
          )}
          <div className={styles.row}>
            {tools.map((tool) => (
              <label key={tool} className={styles.auto}>
                <input
                  type="checkbox"
                  checked={entry.autoApprove.has(tool)}
                  disabled={submitting}
                  onChange={(event) => {
                    const checked = event.target.checked;
                    updatePlan(conversationId, plan, (current) => {
                      const autoApprove = new Set(current.autoApprove);
                      if (checked) autoApprove.add(tool);
                      else autoApprove.delete(tool);
                      return { autoApprove };
                    });
                  }}
                />
                {m.noMoreAsking(toolLabelOf(tool, plan.items.find((item) => item.tool === tool)?.label).label)}
              </label>
            ))}
            <span className={styles.buttons}>
              <Button disabled={busy || submitting} onClick={() => submit([])}>
                {m.dontChange}
              </Button>
              <Button
                variant="primary"
                busy={submitting}
                disabled={count === 0 || busy || missing > 0}
                {...(missing > 0 ? { tooltip: m.missingFields(missing) } : {})}
                onClick={() => submit(selectedIds)}
              >
                {submitting ? m.submitting : m.applyCount(count)}
              </Button>
            </span>
          </div>
        </footer>
      ) : phase === "decided" ? (
        resumable ? (
          <footer className={styles.foot}>
            <p className={styles.note}>{m.resumeNote}</p>
            <div className={styles.row}>
              <span className={styles.buttons}>
                <Button variant="primary" onClick={onContinue}>
                  {m.continue}
                </Button>
              </span>
            </div>
          </footer>
        ) : null
      ) : (
        <footer className={styles.foot}>
          <p className={styles.note} role="status">
            {phase === "superseded"
              ? m.supersededNote
              : phase === "expired"
                ? m.expiredNote(name)
                : m.goneNote}
          </p>
        </footer>
      )}
    </section>
  );
}
