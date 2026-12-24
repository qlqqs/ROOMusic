import { Link } from "@tanstack/react-router";
import { ArrowDown, ArrowUp, ChevronRight, DatabasePlus, DatabaseZap, Pause, Play, PlugZap } from "lucide-react";
import { type KeyboardEvent, type ReactNode, useId, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { formatTokens } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, CheckboxRow, Disclosure, FailureNotice, FieldError, Meter, OptionPicker, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast, useToast } from "../../../shared/ui";
import { utf8ByteLength } from "../../../shared/lib/bytes";
import type { CorrectionProgressDTO, CurationModelProgressDTO, CurationSettingsDTO } from "../api/decoders";
import { modelPauseText, modelUnavailableText, needsAgentSettings } from "../curation-text";
import { type CurationSettingsChange, useCurationConversations, useCurationProgress, useCurationSettings, useCurationSources, useRetryCurationModel, useUpdateCurationSettings } from "../hooks/use-curation";
import { useCorrectionSummary, useRetryCorrections } from "../hooks/use-corrections";
import { IconCount, IconCounts } from "./icon-counts";
import { type CurationLayer, LAYER_KEYS } from "./redo-actions";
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
 * 今天的用量（自动整理开着时）、搁置项与最近的后台会话。整理用的模型与各项上限在 设置 › Agent › 模型用途（CurationModelSettings）。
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
 * 设置 › Agent › 模型用途里管理员的两行（由路由层放进那张卡片）：自动整理用的模型，选中即保存；下面是可展开的整理限额。
 * models 是候选模型；启用者是别的管理员时为空，只能手填。sameReviewModel：当前管理员的审查模型与有效的整理模型相同（U11），说明换成提示另选。
 */
export function CurationModelSettings({ sameReviewModel, models }: { sameReviewModel: boolean; models: readonly { id: string; display_name?: string | undefined }[] }) {
  const m = useMessages(curationMessages);
  const settings = useCurationSettings();
  const progress = useCurationProgress(settings.data);
  return (
    <QueryContent query={progress} loading={<Skeleton label={m.loadingModel} lines={2} />}>
      {(data) =>
        settings.data === undefined ? null : (
          <>
            <CurationModelRow settings={settings.data} sameReviewModel={sameReviewModel} models={models} />
            <CurationLimits settings={settings.data} hint={data.model.context_hint} />
          </>
        )
      }
    </QueryContent>
  );
}

function CurationModelRow({ settings, sameReviewModel, models }: { settings: CurationSettingsDTO; sameReviewModel: boolean; models: readonly { id: string; display_name?: string | undefined }[] }) {
  const m = useMessages(curationMessages);
  const update = useUpdateCurationSettings();
  const toast = useToast();
  useMutationToast(update, { success: m.saved, failure: { title: m.changeFailed } });
  const listed = settings.model === "" || models.length === 0 || models.some((model) => model.id === settings.model);
  return (
    <SettingRow label={m.curation} description={!listed ? m.modelNotListed : sameReviewModel ? m.sameReviewModel : m.curationModelHint} plainLabel>
      {({ descriptionId }) => (
        <OptionPicker
          label={m.curationModel}
          options={models.map((model) => ({ value: model.id, hint: model.display_name }))}
          value={settings.model}
          emptyLabel={m.sameAsChatModel}
          placeholder={models.length === 0 ? m.typeModel : m.searchModel}
          busyValue={update.isPending ? (update.variables.model ?? null) : null}
          describedBy={descriptionId}
          onPick={(model) => {
            if (utf8ByteLength(model) > MAX_MODEL_BYTES) toast.show({ tone: "error", title: m.changeFailed, message: m.modelNameTooLong });
            else update.mutate({ model });
          }}
        />
      )}
    </SettingRow>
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
      <LayerRow layer="description" settings={settings} blocked={blocked} correction={correction} />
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

/** 网络搜索源关着或它要的模型、搜索来源没备齐时，模型补全不会运行；总开关与开启者的原因由这一层的 blocked 说明。 */
function useWebSearchReady(): boolean {
  const web = useCurationSources().data?.items.find((source) => source.id === "web_search");
  return web !== undefined && web.enabled && (web.requirements ?? []).every((requirement) => requirement.ready);
}

/**
 * 模型的一层：开关（不能开时停用并写原因），开着时左侧是暂停/继续，暂停时前面写“已暂停”；自动整理暂停时暂停按钮停用（队列里写随自动整理暂停）。
 * 模型修正一行另有：已修正的张数链到“已处理 › 模型修正”；拒绝率过高自动暂停时，说明换成原因（警示色），暂停按钮换成“继续修正”。
 * 模型补全一行：网络搜索不可用时说明换成提示（警示色），开关仍可操作，开着也要等搜索可用才运行。
 */
function LayerRow({ layer, settings, blocked, correction }: { layer: CurationLayer; settings: CurationSettingsDTO; blocked: ReactNode; correction: CorrectionProgressDTO }) {
  const m = useMessages(curationMessages);
  const update = useUpdateCurationSettings();
  const retry = useRetryCorrections();
  useMutationToast(update, { failure: { title: m.changeFailed } });
  useMutationToast(retry, { key: "correction-continue", success: m.correctionsRequeued });
  const isCorrection = layer === "correction";
  const name = { correction: m.modelCorrection, judgement: m.modelJudgement, description: m.modelDescription }[layer];
  const [enabledKey, pausedKey] = LAYER_KEYS[layer];
  const searchReady = useWebSearchReady();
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
  ) : layer === "description" && !searchReady ? (
    <span className={styles.warning}>{m.descriptionNeedsSearch}</span>
  ) : (
    { correction: m.correctionLayerDescription, judgement: m.judgementLayerDescription, description: m.descriptionLayerDescription }[layer]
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

type LimitsDraft = { concurrency: string; requestSize: string; reply: string; replyUnlimited: boolean; limit: string; unlimited: boolean };
type LimitsErrors = Partial<Record<"concurrency" | "requestSize" | "reply" | "limit", string>>;

/** 单次最多回复从“不限”改成有上限时先填的值。 */
const DEFAULT_REPLY_TOKENS = 8192;

/** 每日上限的单位：服务器的值是整 M（或不限）时按 M 编辑，整 K 时按 K，否则按 token（编辑时不四舍五入）。 */
function limitUnit(limit: number | null): number {
  if (limit === null || limit % MILLION === 0) return MILLION;
  return limit % THOUSAND === 0 ? THOUSAND : 1;
}

function draftOf(settings: CurationSettingsDTO): LimitsDraft {
  const unit = limitUnit(settings.daily_token_limit);
  return {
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
function changeOf(draft: LimitsDraft, settings: CurationSettingsDTO): { change: CurationSettingsChange | null; errors: LimitsErrors } {
  const m = messagesFor(curationMessages);
  const errors: LimitsErrors = {};
  const change: CurationSettingsChange = {};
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
 * 整理限额：折叠时一行摘要（同时几项、每天多少），展开是一张表单：同时运行、上下文长度（单次最多发送与单次最多回复两项）、每日上限，底部一个“保存”。
 * 上下文长度一行本身不填值：说明写后端给的本机模型提示（按模型上下文封顶时写实际单次最多发送），回复有上限且两项都有效时右侧写两项之和。
 * 没有改动时“保存”停用；回车等于点“保存”。只提交和服务器不同的字段，成功后回到服务器的值，失败时保留草稿；收起再展开草稿还在。
 */
function CurationLimits({ settings, hint }: { settings: CurationSettingsDTO; hint: string | null }) {
  const m = useMessages(curationMessages);
  const formId = useId();
  const [open, setOpen] = useState(false);
  const update = useUpdateCurationSettings();
  useMutationToast(update, { success: m.saved, failure: { title: m.changeFailed } });
  const [draft, setDraft] = useState<LimitsDraft | null>(null);
  const [errors, setErrors] = useState<LimitsErrors>({});
  const limitRef = useRef<HTMLInputElement>(null);
  const replyRef = useRef<HTMLInputElement>(null);
  const form = draft ?? draftOf(settings);
  const pending = changeOf(form, settings);
  const dirty = draft !== null && (pending.change === null || Object.keys(pending.change).length > 0);
  const edit = (patch: Partial<LimitsDraft>, field?: keyof LimitsErrors) => {
    setDraft({ ...form, ...patch });
    if (field !== undefined) setErrors((current) => ({ ...current, [field]: undefined }));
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
  const summary = m.limitsSummary(settings.model_concurrency, settings.daily_token_limit === null ? null : formatTokens(settings.daily_token_limit));
  return (
    <>
      <div className={styles.limitsHead} data-settings-flush="">
        <button type="button" className={styles.limitsToggle} aria-expanded={open} aria-controls={open ? formId : undefined} onClick={() => setOpen(!open)}>
          <ChevronRight size={16} aria-hidden="true" />
          {m.curationLimits}
        </button>
        <span className={styles.limitsSummary}>{dirty ? m.unsavedChanges : open ? null : summary}</span>
      </div>
      {open ? <div id={formId} role="group" aria-label={m.curationLimits} className={styles.limits} data-settings-flush="">
      <SettingRow label={m.concurrency} description={m.concurrencyDescription} nested>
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
      <SettingRow label={m.contextLength} description={hint ?? undefined} nested plainLabel>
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
      <SettingRow label={m.dailyLimit} description={limitDescription(settings.daily_token_limit)} nested plainLabel>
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
      </div> : null}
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
