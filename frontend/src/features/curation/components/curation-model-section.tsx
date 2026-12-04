import { Link } from "@tanstack/react-router";
import { ArrowDown, ArrowUp, Archive, Check, Clock, DatabasePlus, DatabaseZap, LoaderCircle, PlugZap } from "lucide-react";
import { useRef, useState, type KeyboardEvent } from "react";
import { flushSync } from "react-dom";
import { formatCount, formatTokens } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, CheckboxRow, Disclosure, FailureNotice, FieldError, Meter, QueryContent, SettingRow, SettingsGroup, Skeleton } from "../../../shared/ui";
import { utf8ByteLength } from "../../auth";
import type { CorrectionProgressDTO, CurationModelProgressDTO, CurationSettingsDTO } from "../api/decoders";
import { modelPauseText, modelStateText, modelUnavailableText, needsAgentSettings } from "../curation-text";
import { useCurationConversations, useCurationProgress, useRetryCurationModel, useUpdateCurationSettings, type CurationSettingsChange } from "../hooks/use-curation";
import { CorrectionsRow } from "./corrections-row";
import { IconCount, IconCounts } from "./icon-counts";
import { ShelvedItems } from "./retry-items";
import styles from "./curation-sections.module.css";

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
  const progress = useCurationProgress(settings);
  const [savedText, setSavedText] = useState("");
  const neverEnabled = settings !== undefined && !settings.enabled && settings.enabled_at === null;
  return (
    <SettingsGroup
      title="模型判断"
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
        <p className={styles.groupNote}>启用总开关并在 Agent 设置中配置模型接口后，识别仍按规则自动完成；模型会依据本地文件名和标签修正扫描结果（每个值都会核对来源），并负责以下核对：错字还是有意写法、是否为同一位艺人、艺人合并、同一专辑的两份副本合并。</p>
      ) : (
        <QueryContent query={progress} loading={<Skeleton label="正在加载模型判断…" lines={4} />}>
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
  const reason = model.unavailable_reason;
  const items = model.items;
  const total = model.today.input_tokens + model.today.output_tokens;
  const limit = model.daily_token_limit;
  // 整理链 E 起不再有等人处理的项（waiting_human 固定为 0），这里不列。
  const counts = [
    { label: "等待模型", count: items.waiting_model, icon: <Clock size={16} aria-hidden="true" /> },
    { label: "处理中", count: items.in_progress, icon: <LoaderCircle size={16} aria-hidden="true" /> },
    { label: "搁置", count: items.shelved, icon: <Archive size={16} aria-hidden="true" /> },
  ];
  // 接口的输入已含缓存读取与创建；四格照 sub2api 拆开写（未走缓存的输入、输出、缓存读取、缓存创建，四格之和是总量），
  // 命中率是缓存读取占全部输入的比例，没有输入时不写。
  const { cached_input_tokens: cacheRead, cache_write_tokens: cacheWrite, input_tokens: input, output_tokens: output } = model.today;
  const uncached = Math.max(0, input - cacheRead - cacheWrite);
  const cacheRate = input === 0 ? undefined : `命中 ${Math.round((cacheRead / input) * 100)}%`;
  const todayNote =
    model.state === "limit_reached"
      ? model.retry_at === null
        ? "已达上限，明天继续。"
        : `已达上限，将于 ${formatDateTime(model.retry_at)} 继续。`
      : `服务器日期 ${model.today.date}，整理与艺人联网共用，不含管家对话。`;
  // 本地每日上限由状态本身说明；其余暂停写出原因与恢复方式，优先于笼统的不可用原因。
  const pause = model.pause_kind === null || model.pause_kind === "daily_limit" ? null : modelPauseText(model.pause_kind, model.reason_detail, model.retry_at);
  return (
    <>
      <SettingRow label="状态" plainLabel>
        <span className={styles.value}>
          {modelStateText[model.state]}
          {model.running > 0 ? ` · 同时 ${formatCount(model.running)}/${formatCount(model.concurrency)} 项` : ""}
          {pause !== null ? `：${pause}。` : model.state === "unavailable" && reason !== null ? `：${modelUnavailableText(reason, mine)}` : ""}
          {mine && needsAgentSettings(reason) ? (
            <>
              {" "}
              <Link to={AGENT_SETTINGS}>前往 Agent 设置</Link>
            </>
          ) : null}
        </span>
        {model.can_retry ? <RetryModelButton /> : null}
      </SettingRow>
      <ModelForm settings={settings} hint={model.context_hint} sameReviewModel={sameReviewModel} onSaved={onSaved} />
      <SettingRow label="今天" description={todayNote} plainLabel>
        <span className={styles.meterValue}>
          {limit === null ? null : (
            <span className={styles.meter} title={`共 ${formatTokens(total)} / ${formatTokens(limit)} token`}>
              <Meter label="今天的用量" value={total} max={limit} />
            </span>
          )}
          <IconCounts grid>
            <IconCount icon={<ArrowUp size={16} aria-hidden="true" />} label="输入（不含缓存）" count={uncached} unit="token" display={formatTokens(uncached)} />
            <IconCount icon={<ArrowDown size={16} aria-hidden="true" />} label="输出" count={output} unit="token" display={formatTokens(output)} />
            <IconCount icon={<DatabaseZap size={16} aria-hidden="true" />} label="缓存读取" count={cacheRead} unit="token" display={formatTokens(cacheRead)} {...(cacheRate === undefined ? {} : { extra: cacheRate })} />
            <IconCount icon={<DatabasePlus size={16} aria-hidden="true" />} label="缓存创建" count={cacheWrite} unit="token" display={formatTokens(cacheWrite)} />
          </IconCounts>
        </span>
      </SettingRow>
      <SettingRow label="待定项" plainLabel>
        {counts.every((entry) => entry.count === 0) ? (
          <span className={`${styles.value} ${styles.none}`}>没有</span>
        ) : (
          <IconCounts>
            {counts.map((entry) => (entry.count === 0 ? null : <IconCount key={entry.label} icon={entry.icon} label={entry.label} count={entry.count} unit="项" />))}
          </IconCounts>
        )}
      </SettingRow>
      {items.shelved > 0 ? <Disclosure title="搁置项" detail={`（${formatCount(items.shelved)}）`}><ShelvedItems /></Disclosure> : null}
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
  const errors: ModelErrors = {};
  const change: CurationSettingsChange = {};
  const model = draft.model.trim();
  if (utf8ByteLength(model) > MAX_MODEL_BYTES) errors.model = "模型名称过长（最多 200 字节）。";
  else if (model !== settings.model) change.model = model;
  const concurrency = integerIn(draft.concurrency, 1, 16);
  if (concurrency === null) errors.concurrency = "请输入 1 到 16 之间的整数。";
  else if (concurrency !== settings.model_concurrency) change.model_concurrency = concurrency;
  const requestSize = integerIn(draft.requestSize, 1, MAX_LIMIT_TOKENS);
  if (requestSize === null) errors.requestSize = `请输入 1 到 ${formatCount(MAX_LIMIT_TOKENS)} 之间的整数。`;
  else if (requestSize !== settings.max_request_tokens) change.max_request_tokens = requestSize;
  if (draft.unlimited) {
    if (settings.daily_token_limit !== null) change.daily_token_limit = null;
  } else {
    const unit = limitUnit(settings.daily_token_limit);
    const limit = integerIn(draft.limit, 1, MAX_LIMIT_TOKENS / unit);
    if (limit === null) errors.limit = `请输入 1 到 ${formatCount(MAX_LIMIT_TOKENS / unit)} 之间的整数。`;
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
        onSaved("已保存");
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
      审查模型与此模型相同，审查的独立性有限。可以在 <Link to={AGENT_SETTINGS}>Agent 设置</Link>中另选审查模型。
    </>
  ) : (
    "留空则使用启用者的对话模型。"
  );
  return (
    <>
      <SettingRow label="整理用的模型" description={modelDescription} plainLabel>
        {(ids) => (
          <div className={styles.field}>
            <input
              id={ids.controlId}
              className={styles.input}
              aria-label="整理用的模型"
              aria-describedby={ids.descriptionId}
              aria-invalid={errors.model === undefined ? undefined : true}
              spellCheck={false}
              autoComplete="off"
              placeholder="与对话模型相同"
              value={form.model}
              onChange={(event) => edit({ model: event.target.value }, "model")}
              onKeyDown={onKeyDown}
            />
            <ErrorLine error={errors.model ?? null} />
          </div>
        )}
      </SettingRow>
      <SettingRow label="同时运行" description="模型同时处理的项数；同一艺人的项不会同时处理。服务商限速时会自动降低速度。">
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
                项
              </span>
            </div>
            <ErrorLine error={errors.concurrency ?? null} />
          </div>
        )}
      </SettingRow>
      <SettingRow label="单次最多发送" description={`单次请求最多发送的 token 数，只计算发送内容，超出时分批发送。${hint ?? ""}`}>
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
      <SettingRow label="每日上限" description={limitDescription(settings.daily_token_limit)} plainLabel>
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
                aria-label="每日上限"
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
                不限
              </CheckboxRow>
            </div>
            <ErrorLine error={form.unlimited ? null : (errors.limit ?? null)} />
          </div>
        )}
      </SettingRow>
      <div className={styles.saveRow}>
        {dirty ? <span className={styles.unsaved}>有未保存的更改</span> : null}
        {dirty ? (
          <Button
            onClick={() => {
              setDraft(null);
              setErrors({});
              update.reset();
            }}
          >
            放弃更改
          </Button>
        ) : null}
        <Button variant="primary" busy={update.isPending} disabled={!dirty} onClick={submit}>
          {update.isPending ? "正在保存…" : "保存"}
        </Button>
      </div>
      {update.isError ? <FailureNotice error={update.error} context="write" /> : null}
    </>
  );
}

function limitDescription(limit: number | null): string {
  return limit === null ? "不限：整理和艺人联网不受每日用量限制。" : `整理和艺人联网每天共用 ${formatTokens(limit)} token，达到后当天不再发起新请求。`;
}

/** 状态行尾的“测试模型连接”：用开启者的配置发一次小请求，成功后暂停解除；失败时就近提示。只在服务器说能测试时出现。 */
function RetryModelButton() {
  const retry = useRetryCurationModel();
  return (
    <>
      <Button variant="icon" icon={<PlugZap size={16} />} label="测试模型连接" onClick={() => retry.mutate()} disabled={retry.isPending} />
      {retry.isError ? <FailureNotice error={retry.error} context="write" /> : null}
    </>
  );
}

/** 最近的后台会话（当前管理员名下）：每个一个链接到管家的会话页；没有时不显示这一行。 */
function RecentConversations() {
  const conversations = useCurationConversations();
  const data = conversations.data;
  if (data === undefined || data.items.length === 0) return null;
  return (
    <SettingRow
      label="后台会话"
      description={data.pagination.total > data.items.length ? `共 ${formatCount(data.pagination.total)} 个，此处列出最近的 ${formatCount(data.items.length)} 个。` : "点击可以查看模型查询的内容和判断依据。"}
      plainLabel
    >
      <ul className={styles.linkList}>
        {data.items.map((item) => (
          <li key={item.id}>
            <Link to="/steward/$conversationId" params={{ conversationId: item.id }}>
              {item.title === "" ? "自动整理" : item.title}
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
