import { Link } from "@tanstack/react-router";
import { Archive, ArrowDown, ArrowUp, Check, Clock, DatabasePlus, DatabaseZap, LoaderCircle, PlugZap } from "lucide-react";
import { type KeyboardEvent, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { formatTokens } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, CheckboxRow, Disclosure, FailureNotice, FieldError, Meter, QueryContent, SettingRow, SettingsGroup, Skeleton } from "../../../shared/ui";
import { utf8ByteLength } from "../../auth";
import type { CorrectionProgressDTO, CurationModelProgressDTO, CurationSettingsDTO } from "../api/decoders";
import { modelPauseText, modelStateText, modelUnavailableText, needsAgentSettings } from "../curation-text";
import { type CurationSettingsChange, useCurationConversations, useCurationProgress, useRetryCurationModel, useUpdateCurationSettings } from "../hooks/use-curation";
import { CorrectionsRow } from "./corrections-row";
import { IconCount, IconCounts } from "./icon-counts";
import { ShelvedItems } from "./retry-items";
import styles from "./curation-sections.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

const AGENT_SETTINGS = "/settings/agent";
const MAX_MODEL_BYTES = 200;
const MILLION = 1_000_000;
const THOUSAND = 1_000;
/** 每日上限按哪一档编辑，以及输入框后面写的单位。 */
const LIMIT_UNIT_TEXT: Readonly<Record<number, string>> = { [MILLION]: "M token", [THOUSAND]: "K token", 1: "token" };
const MAX_LIMIT_TOKENS = 1_000_000_000_000;

/**
 * “模型判断”卡片（M7 D、E2，整理链 G，ADR 0009 第 6 节）：模型层的状态与暂停原因（能测试连接时行尾有按钮）、整理用的模型、同时运行数、
 * 单次最多发送、整理与艺人联网共用的每日 token 上限、今天的用量、待定项各状态的数目、最近的后台会话。
 * 模型、同时运行、单次最多发送与每日上限是一张表单，改完点“保存”（没有改动时停用，有改动时提示未保存），失败保留草稿并就近提示。
 * 待定项之后是“模型修正”一行（ADR 0010 第 3 节）：数目链到“外部匹配 › 模型修正”，逐张的修正与撤销都在那里。
 * mine：当前管理员就是开启者（原因说的是他自己的管家设置，可以链接过去）；sameReviewModel：他的审查模型与有效的整理模型相同（U11）。
 */
export function CurationModelSection({ settings, mine, sameReviewModel }: { settings: CurationSettingsDTO | undefined; mine: boolean; sameReviewModel: boolean }) {
  const m = useMessages(curationMessages);
  const progress = useCurationProgress(settings);
  const [savedText, setSavedText] = useState("");
  const neverEnabled = settings !== undefined && !settings.enabled && settings.enabled_at === null;
  return (
    <SettingsGroup
      title={m.modelJudgement}
      status={
        <p role="status" className={styles.saved}>
          {savedText === "" ? null : (
            <>
              <Check size={14} aria-hidden="true" />
              {savedText}
            </>
          )}
        </p>
      }
    >
      {neverEnabled ? (
        <p className={styles.groupNote}>{m.modelGroupNote}</p>
      ) : (
        <QueryContent query={progress} loading={<Skeleton label={m.loadingModel} lines={4} />}>
          {(data) =>
            settings === undefined ? null : (
              <ModelRows model={data.model} correction={data.correction} settings={settings} mine={mine} sameReviewModel={sameReviewModel} onSaved={setSavedText} />
            )
          }
        </QueryContent>
      )}
    </SettingsGroup>
  );
}

function ModelRows({
  model,
  correction,
  settings,
  mine,
  sameReviewModel,
  onSaved,
}: {
  model: CurationModelProgressDTO;
  correction: CorrectionProgressDTO;
  settings: CurationSettingsDTO;
  mine: boolean;
  sameReviewModel: boolean;
  onSaved: (text: string) => void;
}) {
  const m = useMessages(curationMessages);
  const reason = model.unavailable_reason;
  const items = model.items;
  const total = model.today.input_tokens + model.today.output_tokens;
  const limit = model.daily_token_limit;
  // 整理链 E 起不再有等人处理的项（waiting_human 固定为 0），这里不列。
  const counts = [
    { label: m.waitingModel, count: items.waiting_model, icon: <Clock size={16} aria-hidden="true" /> },
    { label: m.inProgressShort, count: items.in_progress, icon: <LoaderCircle size={16} aria-hidden="true" /> },
    { label: m.shelved, count: items.shelved, icon: <Archive size={16} aria-hidden="true" /> },
  ];
  // 接口的输入已含缓存读取与创建；四格照 sub2api 拆开写（未走缓存的输入、输出、缓存读取、缓存创建，四格之和是总量），
  // 命中率是缓存读取占全部输入的比例，没有输入时不写。
  const { cached_input_tokens: cacheRead, cache_write_tokens: cacheWrite, input_tokens: input, output_tokens: output } = model.today;
  const uncached = Math.max(0, input - cacheRead - cacheWrite);
  const cacheRate = input === 0 ? undefined : m.cacheHit(Math.round((cacheRead / input) * 100));
  const todayNote =
    model.state === "limit_reached"
      ? model.retry_at === null
        ? m.limitReachedTomorrow
        : m.limitReachedAt(formatDateTime(model.retry_at))
      : m.todayNote(model.today.date);
  // 本地每日上限由状态本身说明；其余暂停写出原因与恢复方式，优先于笼统的不可用原因。
  const pause = model.pause_kind === null || model.pause_kind === "daily_limit" ? null : modelPauseText(model.pause_kind, model.reason_detail, model.retry_at);
  return (
    <>
      <SettingRow label={m.status} plainLabel>
        <span className={styles.value}>
          {modelStateText[model.state]}
          {model.running > 0 ? m.concurrentItems(model.running, model.concurrency) : ""}
          {pause !== null ? m.pauseSuffix(pause) : model.state === "unavailable" && reason !== null ? m.reasonSuffix(modelUnavailableText(reason, mine)) : ""}
          {mine && needsAgentSettings(reason) ? (
            <>
              {" "}
              <Link to={AGENT_SETTINGS}>{m.goToAgentSettings}</Link>
            </>
          ) : null}
        </span>
        {model.can_retry ? <RetryModelButton /> : null}
      </SettingRow>
      <ModelForm settings={settings} hint={model.context_hint} sameReviewModel={sameReviewModel} onSaved={onSaved} />
      <SettingRow label={m.today} description={todayNote} plainLabel>
        <span className={styles.meterValue}>
          {limit === null ? null : (
            <span className={styles.meter} title={m.totalTokens(formatTokens(total), formatTokens(limit))}>
              <Meter label={m.todayUsage} value={total} max={limit} />
            </span>
          )}
          <IconCounts grid>
            <IconCount icon={<ArrowUp size={16} aria-hidden="true" />} label={m.inputUncached} count={uncached} unit="token" display={formatTokens(uncached)} />
            <IconCount icon={<ArrowDown size={16} aria-hidden="true" />} label={m.output} count={output} unit="token" display={formatTokens(output)} />
            <IconCount icon={<DatabaseZap size={16} aria-hidden="true" />} label={m.cacheRead} count={cacheRead} unit="token" display={formatTokens(cacheRead)} {...(cacheRate === undefined ? {} : { extra: cacheRate })} />
            <IconCount icon={<DatabasePlus size={16} aria-hidden="true" />} label={m.cacheWrite} count={cacheWrite} unit="token" display={formatTokens(cacheWrite)} />
          </IconCounts>
        </span>
      </SettingRow>
      <SettingRow label={m.pendingItems} plainLabel>
        {counts.every((entry) => entry.count === 0) ? (
          <span className={`${styles.value} ${styles.none}`}>{m.none}</span>
        ) : (
          <IconCounts>
            {counts.map((entry) => (entry.count === 0 ? null : <IconCount key={entry.label} icon={entry.icon} label={entry.label} count={entry.count} unit={m.itemUnit} />))}
          </IconCounts>
        )}
      </SettingRow>
      {items.shelved > 0 ? <Disclosure title={m.shelvedItems} detail={m.countParen(items.shelved)}><ShelvedItems /></Disclosure> : null}
      <CorrectionsRow correction={correction} />
      <RecentConversations />
    </>
  );
}

type ModelDraft = { model: string; concurrency: string; requestSize: string; limit: string; unlimited: boolean };
type ModelErrors = Partial<Record<"model" | "concurrency" | "requestSize" | "limit", string>>;

/** 每日上限的单位：服务器的值是整 M（或不限）时按 M 编辑，整 K 时按 K，否则按 token（编辑时不四舍五入）。 */
function limitUnit(limit: number | null): number {
  if (limit === null || limit % MILLION === 0) return MILLION;
  return limit % THOUSAND === 0 ? THOUSAND : 1;
}

function draftOf(settings: CurationSettingsDTO): ModelDraft {
  const unit = limitUnit(settings.daily_token_limit);
  return {
    model: settings.model,
    concurrency: String(settings.model_concurrency),
    requestSize: String(settings.max_request_tokens),
    limit: settings.daily_token_limit === null ? String(10) : String(settings.daily_token_limit / unit),
    unlimited: settings.daily_token_limit === null,
  };
}

const integerIn = (text: string, min: number, max: number): number | null => {
  const trimmed = text.trim();
  const number = /^\d+$/.test(trimmed) ? Number(trimmed) : Number.NaN;
  return number >= min && number <= max ? number : null;
};

/** 校验草稿并算出要提交的改动（只含和服务器不同的字段）；有错误时 change 为 null。 */
function changeOf(draft: ModelDraft, settings: CurationSettingsDTO): { change: CurationSettingsChange | null; errors: ModelErrors } {
  const m = messagesFor(curationMessages);
  const errors: ModelErrors = {};
  const change: CurationSettingsChange = {};
  const model = draft.model.trim();
  if (utf8ByteLength(model) > MAX_MODEL_BYTES) errors.model = m.modelNameTooLong;
  else if (model !== settings.model) change.model = model;
  const concurrency = integerIn(draft.concurrency, 1, 16);
  if (concurrency === null) errors.concurrency = m.concurrencyInvalid;
  else if (concurrency !== settings.model_concurrency) change.model_concurrency = concurrency;
  const requestSize = integerIn(draft.requestSize, 1, MAX_LIMIT_TOKENS);
  if (requestSize === null) errors.requestSize = m.rangeInvalid(MAX_LIMIT_TOKENS);
  else if (requestSize !== settings.max_request_tokens) change.max_request_tokens = requestSize;
  if (draft.unlimited) {
    if (settings.daily_token_limit !== null) change.daily_token_limit = null;
  } else {
    const unit = limitUnit(settings.daily_token_limit);
    const limit = integerIn(draft.limit, 1, MAX_LIMIT_TOKENS / unit);
    if (limit === null) errors.limit = m.rangeInvalid(MAX_LIMIT_TOKENS / unit);
    else if (limit * unit !== settings.daily_token_limit) change.daily_token_limit = limit * unit;
  }
  return { change: Object.keys(errors).length > 0 ? null : change, errors };
}

/**
 * 模型设置是一张表单：整理用的模型、同时运行、单次最多发送、每日上限一起编辑，底部一个“保存”。
 * 没有改动时“保存”停用；有改动时旁边写“有未保存的改动”；回车等于点“保存”。只提交和服务器不同的字段，
 * 成功后写“已保存。”并回到服务器的值，失败时保留草稿并就近提示。
 */
function ModelForm({ settings, hint, sameReviewModel, onSaved }: { settings: CurationSettingsDTO; hint: string | null; sameReviewModel: boolean; onSaved: (text: string) => void }) {
  const m = useMessages(curationMessages);
  const update = useUpdateCurationSettings();
  const [draft, setDraft] = useState<ModelDraft | null>(null);
  const [errors, setErrors] = useState<ModelErrors>({});
  const limitRef = useRef<HTMLInputElement>(null);
  const form = draft ?? draftOf(settings);
  const pending = changeOf(form, settings);
  const dirty = draft !== null && (pending.change === null || Object.keys(pending.change).length > 0);
  const edit = (patch: Partial<ModelDraft>, field?: keyof ModelErrors) => {
    setDraft({ ...form, ...patch });
    if (field !== undefined) setErrors((current) => ({ ...current, [field]: undefined }));
    onSaved("");
  };
  const submit = () => {
    if (!dirty || update.isPending) return;
    const { change, errors: found } = changeOf(form, settings);
    setErrors(found);
    if (change === null) return;
    // 只清掉提交时的那份草稿：保存期间又改了的，留着并照旧提示未保存。
    const submitted = draft;
    update.mutate(change, {
      onSuccess: () => {
        setDraft((current) => (current === submitted ? null : current));
        onSaved(m.saved);
      },
    });
  };
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key !== "Enter") return;
    event.preventDefault();
    submit();
  };
  const unit = limitUnit(settings.daily_token_limit);
  const modelDescription = sameReviewModel ? (
    <>
      {m.sameReviewModelBefore}<Link to={AGENT_SETTINGS}>{m.agentSettings}</Link>{m.sameReviewModelAfter}
    </>
  ) : (
    m.blankUsesChatModel
  );
  return (
    <>
      <SettingRow label={m.curationModel} description={modelDescription} plainLabel>
        {(ids) => (
          <div className={styles.field}>
            <input
              id={ids.controlId}
              className={styles.input}
              aria-label={m.curationModel}
              aria-describedby={ids.descriptionId}
              aria-invalid={errors.model === undefined ? undefined : true}
              spellCheck={false}
              autoComplete="off"
              placeholder={m.sameAsChatModel}
              value={form.model}
              onChange={(event) => edit({ model: event.target.value }, "model")}
              onKeyDown={onKeyDown}
            />
            <ErrorLine error={errors.model ?? null} />
          </div>
        )}
      </SettingRow>
      <SettingRow label={m.concurrency} description={m.concurrencyDescription}>
        {(ids) => (
          <div className={styles.field}>
            <div className={styles.limitRow}>
              <input
                id={ids.controlId}
                type="number"
                inputMode="numeric"
                min={1}
                max={16}
                step={1}
                className={styles.limitInput}
                aria-describedby={ids.descriptionId}
                aria-invalid={errors.concurrency === undefined ? undefined : true}
                value={form.concurrency}
                onChange={(event) => edit({ concurrency: event.target.value }, "concurrency")}
                onKeyDown={onKeyDown}
              />
              <span className={styles.unit} aria-hidden="true">
                {m.itemUnit}
              </span>
            </div>
            <ErrorLine error={errors.concurrency ?? null} />
          </div>
        )}
      </SettingRow>
      <SettingRow label={m.maxPerRequest} description={m.maxPerRequestDescription(hint ?? "")}>
        {(ids) => (
          <div className={styles.field}>
            <div className={styles.limitRow}>
              <input
                id={ids.controlId}
                type="number"
                inputMode="numeric"
                min={1}
                max={MAX_LIMIT_TOKENS}
                step={1}
                className={styles.limitInput}
                aria-describedby={ids.descriptionId}
                aria-invalid={errors.requestSize === undefined ? undefined : true}
                value={form.requestSize}
                onChange={(event) => edit({ requestSize: event.target.value }, "requestSize")}
                onKeyDown={onKeyDown}
              />
              <span className={styles.unit} aria-hidden="true">
                token
              </span>
            </div>
            <ErrorLine error={errors.requestSize ?? null} />
          </div>
        )}
      </SettingRow>
      <SettingRow label={m.dailyLimit} description={limitDescription(settings.daily_token_limit)} plainLabel>
        {(ids) => (
          <div role="group" aria-labelledby={ids.labelId} className={styles.field}>
            <div className={styles.limitRow}>
              <input
                ref={limitRef}
                id={ids.controlId}
                type="number"
                inputMode="numeric"
                min={1}
                max={MAX_LIMIT_TOKENS / unit}
                step={1}
                className={styles.limitInput}
                aria-label={m.dailyLimit}
                aria-invalid={errors.limit === undefined || form.unlimited ? undefined : true}
                disabled={form.unlimited}
                value={form.limit}
                onChange={(event) => edit({ limit: event.target.value }, "limit")}
                onKeyDown={onKeyDown}
              />
              <span className={styles.unit} aria-hidden="true">
                {LIMIT_UNIT_TEXT[unit]}
              </span>
              <CheckboxRow
                checked={form.unlimited}
                onChange={(event) => {
                  const unlimited = event.target.checked;
                  flushSync(() => edit({ unlimited }, "limit"));
                  if (!unlimited) limitRef.current?.focus();
                }}
              >
                {m.unlimited}
              </CheckboxRow>
            </div>
            <ErrorLine error={form.unlimited ? null : (errors.limit ?? null)} />
          </div>
        )}
      </SettingRow>
      <div className={styles.saveRow}>
        {dirty ? <span className={styles.unsaved}>{m.unsavedChanges}</span> : null}
        {dirty ? (
          <Button
            onClick={() => {
              setDraft(null);
              setErrors({});
              update.reset();
            }}
          >
            {m.discardChanges}
          </Button>
        ) : null}
        <Button variant="primary" busy={update.isPending} disabled={!dirty} onClick={submit}>
          {update.isPending ? m.saving : m.save}
        </Button>
      </div>
      {update.isError ? <FailureNotice error={update.error} context="write" /> : null}
    </>
  );
}

function limitDescription(limit: number | null): string {
  const m = messagesFor(curationMessages);
  return limit === null ? m.limitUnlimited : m.limitShared(formatTokens(limit));
}

/** 状态行尾的“测试模型连接”：用开启者的配置发一次小请求，成功后暂停解除；失败时就近提示。只在服务器说能测试时出现。 */
function RetryModelButton() {
  const m = useMessages(curationMessages);
  const retry = useRetryCurationModel();
  return (
    <>
      <Button variant="icon" icon={<PlugZap size={16} />} label={m.testModel} onClick={() => retry.mutate()} disabled={retry.isPending} />
      {retry.isError ? <FailureNotice error={retry.error} context="write" /> : null}
    </>
  );
}

/** 最近的后台会话（当前管理员名下）：每个一个链接到管家的会话页；没有时不显示这一行。 */
function RecentConversations() {
  const m = useMessages(curationMessages);
  const conversations = useCurationConversations();
  const data = conversations.data;
  if (data === undefined || data.items.length === 0) return null;
  return (
    <SettingRow
      label={m.backgroundSessions}
      description={data.pagination.total > data.items.length ? m.sessionsListed(data.pagination.total, data.items.length) : m.sessionsHint}
      plainLabel
    >
      <ul className={styles.linkList}>
        {data.items.map((item) => (
          <li key={item.id}>
            <Link to="/steward/$conversationId" params={{ conversationId: item.id }}>
              {item.title === "" ? m.curation : item.title}
            </Link>
            <span className={styles.meta}> · {formatDateTime(item.updated_at)}</span>
          </li>
        ))}
      </ul>
    </SettingRow>
  );
}

/** 字段错误：没有错误时不渲染（共用的错误行）。 */
function ErrorLine({ error }: { error: string | null }) {
  return error === null ? null : <FieldError>{error}</FieldError>;
}
