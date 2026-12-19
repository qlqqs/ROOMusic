import { Link } from "@tanstack/react-router";
import { ArrowDown, ArrowUp, Check, ChevronRight, CircleStop, DatabasePlus, DatabaseZap, Pause, Play, PlugZap } from "lucide-react";
import { type KeyboardEvent, type ReactNode, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { formatCount, formatTokens } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, CheckboxRow, Disclosure, FailureNotice, FieldError, Meter, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast } from "../../../shared/ui";
import { utf8ByteLength } from "../../auth";
import type { CorrectionProgressDTO, CurationModelProgressDTO, CurationSettingsDTO } from "../api/decoders";
import { modelPauseText, modelUnavailableText, needsAgentSettings } from "../curation-text";
import { type CurationSettingsChange, useCurationConversations, useCurationProgress, useCurationSettings, useRetryCurationModel, useUpdateCurationSettings } from "../hooks/use-curation";
import { useCorrectionSummary, useRetryCorrections } from "../hooks/use-corrections";
import { useDescriptionModelQueue, useDescriptionModelQueueCommand } from "../hooks/use-description-model-queue";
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
 * 后台处理 › “模型整理”（ADR 0009 第 6 节、ADR 0010 第 3 节）：模型修正、模型判断两层各一个开关（开着时左侧是暂停/继续），
 * 今天的用量（自动整理开着时）、搁置项与最近的后台会话。整理用的模型与各项上限在 设置 › Agent 的“整理模型”一组（CurationModelSettings）。
 * 进度数字在页面下方的队列表里，这里不重复。模型层整体出问题（配置、额度、临时故障、连续空回复）时多一行“模型状态”写原因，
 * 能测试连接时组标题右侧是“测试模型连接”。自动整理没开、开启者不可用或没配模型时两层停用，说明写原因，各自保留原来的值。
 * mine：当前管理员就是开启者（原因说的是他自己的管家设置，可以链接过去）。
 */
export function CurationModelSection({ settings, mine }: { settings: CurationSettingsDTO | undefined; mine: boolean }) {
  const m = useMessages(curationMessages);
  const progress = useCurationProgress(settings);
  const canRetry = progress.data?.model.can_retry === true && settings?.enabled === true;
  return (
    <SettingsGroup title={m.modelLayers} action={canRetry ? <RetryModelButton /> : undefined}>
      <QueryContent query={progress} loading={<Skeleton label={m.loadingModel} lines={4} />}>
        {(data) => (settings === undefined ? null : <ModelRows model={data.model} correction={data.correction} settings={settings} mine={mine} />)}
      </QueryContent>
    </SettingsGroup>
  );
}

/**
 * 设置 › Agent › “整理模型”（管理员）：整理用的模型、同时运行、上下文长度（单次最多发送与单次最多回复）、每日上限，一直展开。
 * 上下文长度一行的说明来自整理进度里的 context_hint（按模型上下文封顶时写实际单次最多发送）。
 * sameReviewModel：当前管理员的审查模型与有效的整理模型相同（U11），说明换成提示去上方“模型”一组另选。
 */
export function CurationModelSettings({ sameReviewModel }: { sameReviewModel: boolean }) {
  const m = useMessages(curationMessages);
  const settings = useCurationSettings();
  const progress = useCurationProgress(settings.data);
  const [savedText, setSavedText] = useState("");
  return (
    <SettingsGroup
      title={m.curationModelRow}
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
      <QueryContent query={progress} loading={<Skeleton label={m.loadingModel} lines={4} />}>
        {(data) =>
          settings.data === undefined ? null : <ModelForm settings={settings.data} hint={data.model.context_hint} sameReviewModel={sameReviewModel} onSaved={setSavedText} />
        }
      </QueryContent>
    </SettingsGroup>
  );
}

/** 模型两层为什么不能开：自动整理没开、开启者不可用、没配模型；可以开时为 null。 */
function unavailableText(settings: CurationSettingsDTO, model: CurationModelProgressDTO, mine: boolean): ReactNode {
  const m = messagesFor(curationMessages);
  if (!settings.enabled) return m.needsCuration;
  if (settings.inactive_reason === "enabler_unavailable") return m.curationStopped;
  if (!model.configured) {
    return mine ? (
      <>
        {m.modelNotSetUp} <Link to={AGENT_SETTINGS}>{m.goToAgentSettings}</Link>
      </>
    ) : (
      m.modelNotSetUp
    );
  }
  return null;
}

function ModelRows({ model, correction, settings, mine }: { model: CurationModelProgressDTO; correction: CorrectionProgressDTO; settings: CurationSettingsDTO; mine: boolean }) {
  const m = useMessages(curationMessages);
  const blocked = unavailableText(settings, model, mine);
  const reason = model.unavailable_reason;
  const total = model.today.input_tokens + model.today.output_tokens;
  const limit = model.daily_token_limit;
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
  // 本地每日上限由用量一行说明；其余暂停写出原因与恢复方式，优先于笼统的不可用原因。没配模型的原因写在两层的说明里，不另起一行。
  const pause = model.pause_kind === null || model.pause_kind === "daily_limit" ? null : modelPauseText(model.pause_kind, model.reason_detail, model.retry_at);
  const unavailable = model.state === "unavailable" && reason !== null && model.configured ? modelUnavailableText(reason, mine) : null;
  const problem = blocked === null ? (pause ?? unavailable) : null;
  return (
    <>
      {problem === null ? null : (
        <SettingRow label={m.modelStatus} plainLabel>
          <span className={styles.value}>
            {problem}
            {mine && needsAgentSettings(reason) ? (
              <>
                {" "}
                <Link to={AGENT_SETTINGS}>{m.goToAgentSettings}</Link>
              </>
            ) : null}
          </span>
        </SettingRow>
      )}
      <LayerRow layer="correction" settings={settings} blocked={blocked} correction={correction} />
      <LayerRow layer="judgement" settings={settings} blocked={blocked} correction={correction} />
      <DescriptionModelRow />
      {settings.enabled ? (
      <SettingRow label={m.today} description={`${m.usageShared}${todayNote}`} plainLabel>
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
      ) : null}
      {model.items.shelved > 0 ? <Disclosure title={m.shelvedItems} detail={m.countParen(model.items.shelved)}><ShelvedItems /></Disclosure> : null}
      <RecentConversations />
    </>
  );
}

/**
 * “模型补全”（艺人简介与专辑介绍共用）：不随自动整理自动运行，由管理员在这里开始、停止或接续；艺人页和专辑页另有单项按钮。
 * 在跑时右侧写出本轮已处理几项、共几项，以及本轮已用的 token；整轮额度用完而停止时说明换成原因（警示色），再开始就是新的一轮。
 * 整理模型或管家的网页搜索没配好时只写原因，不给按钮。
 */
function DescriptionModelRow() {
  const m = useMessages(curationMessages);
  const queue = useDescriptionModelQueue();
  const command = useDescriptionModelQueueCommand();
  useMutationToast(command, { failure: { title: m.changeFailed } });
  const data = queue.data;
  if (data === undefined) return null;
  const running = data.state === "running";
  const progress = data.total === 0 ? null : `${formatCount(data.processed)}/${formatCount(data.total)}`;
  const status = running
    ? data.retry_at === null
      ? progress
      : m.quotaUntil(formatDateTime(data.retry_at))
    : data.state === "stopped" && progress !== null
      ? m.stoppedAt(progress)
      : null;
  const usage = data.run_tokens === 0 ? null : m.runTokens(formatTokens(data.run_tokens), formatTokens(data.run_token_limit));
  const description = !data.configured ? (
    m.descriptionModelUnconfigured
  ) : !running && data.stop_reason === "run_limit" ? (
    <span className={styles.warning}>{m.descriptionModelRunLimit}</span>
  ) : (
    m.descriptionModelDescription
  );
  return (
    <SettingRow label={m.descriptionModel} description={description} plainLabel>
      {data.configured ? (
        <span className={styles.switchControls}>
          {status === null ? null : (
            <span className={styles.value} role="status">
              {status}
            </span>
          )}
          {usage === null ? null : <span className={styles.pausedTag}>{usage}</span>}
          <Button
            variant="outline"
            icon={running ? <CircleStop size={16} /> : <Play size={16} />}
            busy={command.isPending}
            disabled={running ? !data.can_stop : !data.can_start}
            onClick={() => command.mutate(running ? "stop" : "start")}
          >
            {running ? m.stopDescriptionModel : data.state === "stopped" && data.stop_reason !== "run_limit" ? m.continueDescriptionModel : m.startDescriptionModel}
          </Button>
        </span>
      ) : null}
    </SettingRow>
  );
}

/**
 * 模型的一层：开关（不能开时停用并写原因），开着时左侧是暂停/继续，暂停时前面写“已暂停”；自动整理暂停时暂停按钮停用（队列里写随自动整理暂停）。
 * 模型修正一行另有：已修正的张数链到“已处理 › 模型修正”；拒绝率过高自动暂停时，说明换成原因（警示色），暂停按钮换成“继续修正”。
 */
function LayerRow({ layer, settings, blocked, correction }: { layer: "correction" | "judgement"; settings: CurationSettingsDTO; blocked: ReactNode; correction: CorrectionProgressDTO }) {
  const m = useMessages(curationMessages);
  const update = useUpdateCurationSettings();
  const retry = useRetryCorrections();
  useMutationToast(update, { failure: { title: m.changeFailed } });
  useMutationToast(retry, { key: "correction-continue", success: m.correctionsRequeued });
  const isCorrection = layer === "correction";
  const name = isCorrection ? m.modelCorrection : m.modelJudgement;
  const enabledKey = isCorrection ? "correction_enabled" : "judgement_enabled";
  const pausedKey = isCorrection ? "correction_paused" : "judgement_paused";
  const enabled = (update.isPending ? update.variables[enabledKey] : undefined) ?? settings[enabledKey];
  const paused = (update.isPending ? update.variables[pausedKey] : undefined) ?? settings[pausedKey];
  const available = blocked === null;
  const autoPaused = isCorrection && correction.pause_reason !== null;
  const pending = correction.waiting + correction.in_progress;
  const corrected = useCorrectionSummary(isCorrection ? pending : 0).data?.corrected_releases;
  const share = correction.rejection_rate === null ? "" : m.because(`${Math.round(correction.rejection_rate * 100)}%`);
  const description = !available ? (
    blocked
  ) : autoPaused && enabled ? (
    <span className={styles.warning}>{m.correctionAutoPaused(share)}</span>
  ) : isCorrection ? (
    m.correctionLayerDescription
  ) : (
    m.judgementLayerDescription
  );
  return (
    <SettingRow label={name} description={description}>
      {({ controlId, descriptionId }) => (
        <span className={styles.switchControls}>
          {isCorrection && available && corrected !== undefined && corrected > 0 ? (
            <Link to="/inbox" search={{ view: "done", category: "corrected" }} className={styles.countLink} aria-label={m.correctedLink(corrected)}>
              <span aria-hidden="true">{m.correctedCount(corrected)}</span>
              <ChevronRight size={16} aria-hidden="true" />
            </Link>
          ) : null}
          {available && enabled ? (
            autoPaused ? (
              <Button variant="outline" busy={retry.isPending} onClick={() => retry.mutate()}>
                {m.continueCorrections}
              </Button>
            ) : (
              <>
                {paused ? <span className={styles.pausedTag}>{m.pausedTag}</span> : null}
                <Button
                  variant="icon"
                  icon={paused ? <Play size={16} /> : <Pause size={16} />}
                  label={paused ? m.resumeNamed(name) : m.pauseNamed(name)}
                  disabled={update.isPending || settings.paused}
                  onClick={() => update.mutate({ [pausedKey]: !paused })}
                />
              </>
            )
          ) : null}
          <Switch
            id={controlId}
            aria-describedby={descriptionId}
            checked={available && enabled}
            disabled={!available || update.isPending}
            onChange={(checked) => update.mutate({ [enabledKey]: checked })}
          />
        </span>
      )}
    </SettingRow>
  );
}

type ModelDraft = { model: string; concurrency: string; requestSize: string; reply: string; replyUnlimited: boolean; limit: string; unlimited: boolean };
type ModelErrors = Partial<Record<"model" | "concurrency" | "requestSize" | "reply" | "limit", string>>;

/** 单次最多回复从“不限”改成有上限时先填的值。 */
const DEFAULT_REPLY_TOKENS = 8192;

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
    reply: String(settings.max_output_tokens ?? DEFAULT_REPLY_TOKENS),
    replyUnlimited: settings.max_output_tokens === null,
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
  if (draft.replyUnlimited) {
    if (settings.max_output_tokens !== null) change.max_output_tokens = null;
  } else {
    const reply = integerIn(draft.reply, 1, MAX_LIMIT_TOKENS);
    if (reply === null) errors.reply = m.rangeInvalid(MAX_LIMIT_TOKENS);
    else if (reply !== settings.max_output_tokens) change.max_output_tokens = reply;
  }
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
 * 模型设置是一张表单：整理用的模型、同时运行、上下文长度（单次最多发送与单次最多回复两项）、每日上限一起编辑，底部一个“保存”。
 * 上下文长度一行本身不填值：说明写后端给的本机模型提示，回复有上限且两项都有效时右侧写两项之和，便于对照模型服务加载的上下文。
 * 没有改动时“保存”停用；有改动时旁边写“有未保存的改动”；回车等于点“保存”。只提交和服务器不同的字段，
 * 成功后写“已保存。”并回到服务器的值，失败时保留草稿并就近提示。
 */
function ModelForm({ settings, hint, sameReviewModel, onSaved }: { settings: CurationSettingsDTO; hint: string | null; sameReviewModel: boolean; onSaved: (text: string) => void }) {
  const m = useMessages(curationMessages);
  const update = useUpdateCurationSettings();
  const [draft, setDraft] = useState<ModelDraft | null>(null);
  const [errors, setErrors] = useState<ModelErrors>({});
  const limitRef = useRef<HTMLInputElement>(null);
  const replyRef = useRef<HTMLInputElement>(null);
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
  const sent = integerIn(form.requestSize, 1, MAX_LIMIT_TOKENS);
  const reply = form.replyUnlimited ? null : integerIn(form.reply, 1, MAX_LIMIT_TOKENS);
  const modelDescription = sameReviewModel ? m.sameReviewModel : m.blankUsesChatModel;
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
      <SettingRow label={m.contextLength} description={hint ?? undefined} plainLabel>
        {sent === null || reply === null ? null : <span className={styles.value}>{m.contextTotal(sent + reply)}</span>}
      </SettingRow>
      <SettingRow label={m.maxPerRequest} description={m.maxPerRequestDescription} nested>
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
      <SettingRow label={m.maxReply} description={m.maxReplyDescription} nested plainLabel>
        {(ids) => (
          <div role="group" aria-labelledby={ids.labelId} aria-describedby={ids.descriptionId} className={styles.field}>
            <div className={styles.limitRow}>
              <input
                ref={replyRef}
                id={ids.controlId}
                type="number"
                inputMode="numeric"
                min={1}
                max={MAX_LIMIT_TOKENS}
                step={1}
                className={styles.limitInput}
                aria-label={m.maxReply}
                aria-invalid={errors.reply === undefined || form.replyUnlimited ? undefined : true}
                disabled={form.replyUnlimited}
                value={form.reply}
                onChange={(event) => edit({ reply: event.target.value }, "reply")}
                onKeyDown={onKeyDown}
              />
              <span className={styles.unit} aria-hidden="true">
                token
              </span>
              <CheckboxRow
                checked={form.replyUnlimited}
                onChange={(event) => {
                  const replyUnlimited = event.target.checked;
                  flushSync(() => edit({ replyUnlimited }, "reply"));
                  if (!replyUnlimited) replyRef.current?.focus();
                }}
              >
                {m.unlimited}
              </CheckboxRow>
            </div>
            <ErrorLine error={form.replyUnlimited ? null : (errors.reply ?? null)} />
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

/** 组标题右侧的“测试模型连接”：用开启者的配置发一次小请求，成功后暂停解除；失败时就近提示。只在服务器说能测试时出现。 */
function RetryModelButton() {
  const m = useMessages(curationMessages);
  const retry = useRetryCurationModel();
  return (
    <>
      <Button icon={<PlugZap size={16} />} onClick={() => retry.mutate()} busy={retry.isPending}>
        {m.testModel}
      </Button>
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
