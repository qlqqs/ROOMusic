import { PencilLine, TriangleAlert, Wand } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { failureOf, isHttpFailure, isOutcomeUncertain } from "../../../shared/api";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { Button, FailureNotice, LoadFailure, ModalDialog, Notice, Skeleton, StatusTag, TextArea, TextField } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import type { TrackCorrectableField, TrackCorrectionStateDTO } from "../api/decoders";
import { correctTrack, fetchTrackCorrections, type TrackCorrectionChange } from "../api/endpoints";
import { autoValueShown, sourceName } from "../change-summary";
import { creditRoleKey, creditRoleLabel } from "../../catalog/labels";
import { displayValue, trackFieldLabels } from "../labels";
import { governanceKeys } from "../query-keys";
import styles from "./edit-release-dialog.module.css";
import { governanceFailureMessages } from "./governance-messages";

type TrackField = TrackCorrectionStateDTO["fields"][number];
type Draft = { custom: boolean; text: string };
type FieldValueJSON = TrackField["effective_value"];

const trackMessages: Readonly<Record<string, string>> = {
  ...governanceFailureMessages,
  revision_conflict: "此曲目已被修改，已重新加载，请核对后再保存。",
  no_changes: "与当前显示的内容相同，没有需要保存的修改。",
};

/** 一行一项的字段：角色署名每行“角色：名字”，作品每行一个作品名；歌词是多行原文。 */
const MULTILINE: readonly TrackCorrectableField[] = ["role_credits", "works", "lyrics"];
const REQUIRED: readonly TrackCorrectableField[] = ["title", "artist"];
const hints: Partial<Record<TrackCorrectableField, string>> = {
  role_credits: "每行一位，格式为“作曲：张三”；角色可以使用中文名或 composer 这样的键。",
  works: "每行一个作品名。",
  track_number: "可以是数字，也可以是 A1 这样的面编号。",
};

type WorkJSON = { title: string; mbid?: string; credits: { role: string; name: string; mbid?: string }[] };

/** 值在输入框里的写法。 */
function textOf(field: TrackCorrectableField, value: FieldValueJSON | null | undefined): string {
  if (value === null || value === undefined) return "";
  if (field === "role_credits" && Array.isArray(value)) {
    return (value as { role: string; name: string }[]).map((credit) => `${creditRoleLabel(credit.role)}：${credit.name}`).join("\n");
  }
  if (field === "works" && Array.isArray(value)) return (value as WorkJSON[]).map((work) => work.title).join("\n");
  return typeof value === "string" ? value : String(value);
}

/** 输入框里的文字换成要提交的值；不合格式时给出错误。空内容表示留空（标题与艺人除外）。 */
function valueOf(field: TrackField, text: string): { value: FieldValueJSON | null } | { error: string } {
  const label = trackFieldLabels[field.field] ?? field.field;
  const trimmed = field.field === "lyrics" ? text.replace(/\s+$/u, "") : text.trim();
  if (trimmed === "") return REQUIRED.includes(field.field) ? { error: `${label}不能留空。` } : { value: null };
  switch (field.field) {
    case "disc_number":
      return /^\d{1,3}$/.test(trimmed) && Number(trimmed) >= 1 ? { value: Number(trimmed) } : { error: "请填写从 1 开始的碟号。" };
    case "role_credits": {
      const credits: { role: string; name: string }[] = [];
      for (const line of trimmed.split("\n").map((item) => item.trim()).filter((item) => item !== "")) {
        const match = /^([^：:]+)[：:](.+)$/u.exec(line);
        if (match === null || match[1] === undefined || match[2] === undefined || match[2].trim() === "") return { error: `“${line}”应写成“角色：名称”。` };
        credits.push({ role: creditRoleKey(match[1]), name: match[2].trim() });
      }
      return { value: credits };
    }
    case "works": {
      // 原有作品的署名与编号按作品名保留，只改名字或增删作品时不丢。
      const previous = new Map(((Array.isArray(field.effective_value) ? field.effective_value : []) as WorkJSON[]).map((work) => [work.title, work]));
      const titles = trimmed.split("\n").map((item) => item.trim()).filter((item) => item !== "");
      return { value: titles.map((title): WorkJSON => previous.get(title) ?? { title, credits: [] }) as FieldValueJSON };
    }
    default:
      return { value: trimmed };
  }
}

/** 字段的草稿：有人工修正时默认是“自定义”且填着修正值，否则是“使用扫描值（或自动补全的值）”。 */
function draftOf(field: TrackField, edits: Partial<Record<TrackCorrectableField, Draft>>): Draft {
  const current = field.correction === null ? field.effective_value : field.correction.mode === "null" ? null : field.correction.value;
  return edits[field.field] ?? { custom: field.correction !== null, text: textOf(field.field, current) };
}

/** 要提交的修改：自定义且与当前修正不同 → set（空内容 → null，留空）；原来有修正、改回“使用扫描值” → clear。 */
function planOf(state: TrackCorrectionStateDTO, edits: Partial<Record<TrackCorrectableField, Draft>>) {
  const changes: Partial<Record<TrackCorrectableField, TrackCorrectionChange>> = {};
  const errors: Partial<Record<TrackCorrectableField, string>> = {};
  for (const field of state.fields) {
    const draft = draftOf(field, edits);
    if (draft.custom) {
      const parsed = valueOf(field, draft.text);
      if ("error" in parsed) {
        errors[field.field] = parsed.error;
        continue;
      }
      const current = field.correction === null ? undefined : field.correction.mode === "null" ? null : field.correction.value;
      if (JSON.stringify(parsed.value) === JSON.stringify(current)) continue;
      changes[field.field] = parsed.value === null ? { mode: "null" } : { mode: "set", value: parsed.value };
    } else if (field.correction !== null) {
      changes[field.field] = { mode: "clear" };
    }
  }
  return { changes, errors, fields: Object.keys(changes) as TrackCorrectableField[] };
}

type FieldEditorProps = { field: TrackField; focused: boolean; reason: string | null; draft: Draft; error: string | null; disabled: boolean; onChange: (draft: Draft) => void };

function FieldEditor({ field, focused, reason, draft, error, disabled, onChange }: FieldEditorProps) {
  const ref = useRef<HTMLFieldSetElement>(null);
  // 从元数据页的字段条目打开时定位到这个字段（与编辑发行信息相同：滚到中间、焦点落在选中的单选项上、金色框）。
  useEffect(() => {
    if (!focused) return;
    ref.current?.scrollIntoView({ block: "center" });
    ref.current?.querySelector<HTMLInputElement>("input:checked, input")?.focus({ preventScroll: true });
  }, [focused]);
  const name = useId();
  const label = trackFieldLabels[field.field] ?? field.field;
  const autoShown = autoValueShown(field);
  return (
    <fieldset ref={ref} className={styles.field} data-focused={focused ? "" : undefined} disabled={disabled}>
      <legend className={styles.legend}>
        {label}
        {field.correction === null ? null : (
          <StatusTag tone="accent" icon={<PencilLine size={12} />}>
            人工修正
          </StatusTag>
        )}
      </legend>
      {focused && reason !== null ? (
        <p className={styles.focusReason}>
          <TriangleAlert size={13} aria-hidden="true" /> 无法确定：{reason}
        </p>
      ) : null}
      <div className={styles.facts}>
        <p className={styles.fact}>
          <span className={styles.factLabel}>扫描值</span>
          <span className={styles.factValue}>{displayValue(field.scan_value, field.field)}</span>
          {field.uncertain ? (
            <StatusTag tone="outline" icon={<TriangleAlert size={12} />}>
              扫描结果不确定
            </StatusTag>
          ) : null}
        </p>
        {field.auto === null || !autoShown ? null : (
          <p className={styles.fact}>
            <span className={styles.factLabel}>自动补全</span>
            <span className={styles.factValue}>{displayValue(field.auto.value ?? null, field.field)}</span>
            <StatusTag tone="neutral" icon={<Wand size={12} />}>
              {sourceName(field.auto.provider)}
            </StatusTag>
          </p>
        )}
      </div>
      <div className={styles.modes}>
        <label className={styles.mode}>
          <input type="radio" name={name} checked={!draft.custom} onChange={() => onChange({ ...draft, custom: false })} />
          {autoShown ? "使用自动补全的值" : "使用扫描值"}
        </label>
        <label className={styles.mode}>
          <input type="radio" name={name} checked={draft.custom} onChange={() => onChange({ ...draft, custom: true })} />
          自定义
        </label>
      </div>
      {!draft.custom ? null : MULTILINE.includes(field.field) ? (
        <TextArea
          label={`${label}（自定义）`}
          value={draft.text}
          error={error}
          rows={field.field === "lyrics" ? 8 : 4}
          {...(hints[field.field] === undefined ? {} : { description: hints[field.field] })}
          onChange={(event) => onChange({ custom: true, text: event.target.value })}
        />
      ) : (
        <TextField
          label={`${label}（自定义）`}
          value={draft.text}
          error={error}
          autoComplete="off"
          {...(field.field === "disc_number" ? { inputMode: "numeric" as const } : {})}
          {...(hints[field.field] === undefined ? {} : { description: hints[field.field] })}
          onChange={(event) => onChange({ custom: true, text: event.target.value })}
        />
      )}
    </fieldset>
  );
}

type EditFieldsProps = { state: TrackCorrectionStateDTO; trackId: string; focusField: TrackCorrectableField | null; focusReason: string | null; refresh: () => Promise<unknown> | void; onClose: () => void };

function EditFields({ state, trackId, focusField, focusReason, refresh, onClose }: EditFieldsProps) {
  const summaryId = useId();
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const [edits, setEdits] = useState<Partial<Record<TrackCorrectableField, Draft>>>({});
  const plan = useMemo(() => planOf(state, edits), [state, edits]);
  const errorCount = Object.keys(plan.errors).length;
  // 同一份修改的重试沿用同一个幂等键；修改内容变了就换新键。
  const key = useRef<{ body: string; key: string } | null>(null);
  const save = useMutation({
    mutationFn: () => {
      const body = JSON.stringify([state.revision, plan.changes]);
      if (key.current?.body !== body) key.current = { body, key: newIdempotencyKey() };
      return correctTrack(trackId, state.revision, plan.changes, key.current.key);
    },
    onSuccess: () => onClose(),
    onSettled: async () => {
      if (!scope.isCurrent()) return;
      await Promise.all([queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) }), refresh()]);
    },
  });
  const failure = save.isError ? failureOf(save.error) : null;
  const uncertain = failure !== null && isOutcomeUncertain(failure);
  const summary =
    errorCount > 0 ? `有 ${errorCount} 个字段需要修正后才能保存。` : plan.fields.length === 0 ? "还没有修改任何字段。" : `将修改：${plan.fields.map((field) => trackFieldLabels[field] ?? field).join("、")}。`;
  return (
    <>
      <div className={styles.fields}>
        {state.fields.map((field) => (
          <FieldEditor
            key={field.field}
            field={field}
            focused={field.field === focusField}
            reason={field.field === focusField ? focusReason : null}
            draft={draftOf(field, edits)}
            error={plan.errors[field.field] ?? null}
            disabled={save.isPending}
            onChange={(draft) => setEdits((current) => ({ ...current, [field.field]: draft }))}
          />
        ))}
      </div>
      <div className={styles.footer}>
        {save.isError ? (
          isHttpFailure(failure, 409, "revision_conflict") ? (
            <Notice tone="warning" title="此曲目已被修改">
              已重新加载，你的输入已保留，请核对后再保存。
            </Notice>
          ) : (
            <FailureNotice error={save.error} context="write" messages={trackMessages} title={uncertain ? "无法确认结果" : "无法保存"} />
          )
        ) : null}
        <p id={summaryId} className={styles.summary} aria-live="polite">
          {summary}
        </p>
        <div className={styles.actions}>
          <Button onClick={onClose} disabled={save.isPending}>
            取消
          </Button>
          <Button variant="primary" busy={save.isPending} disabled={(plan.fields.length === 0 || errorCount > 0) && !uncertain} aria-describedby={summaryId} onClick={() => save.mutate()}>
            {save.isPending ? "正在保存…" : uncertain ? "重试保存" : "保存修改"}
          </Button>
        </div>
      </div>
    </>
  );
}

/**
 * 修正曲目信息（M7 I，管理员）：页面上显示的曲目字段（标题、艺人、曲号、碟号、角色署名、作品、歌词）各自二选一——使用扫描值（显示的是自动补全的值时写明）或自定义；
 * 标题与艺人不能留空，其余字段自定义成空内容就是留空。
 * 只提交确有变化的字段，带上这首曲目自己的人工修改版本号；409 时重新载入、保留输入；结果不确定时用同一个幂等键“重试保存”。
 * 打开时才读取状态（不缓存）；保存之后刷新治理数据并调 app 的刷新（专辑详情、搜索等）。
 * 给了 focusField 时打开后定位到这个字段（元数据页的曲目字段条目），focusReason 是条目上写的原因。
 */
export function EditTrackDialog({
  trackId,
  trackTitle,
  focusField = null,
  focusReason = null,
  refresh,
  onClose,
}: {
  trackId: string;
  trackTitle: string;
  focusField?: TrackCorrectableField | null | undefined;
  focusReason?: string | null | undefined;
  refresh: () => Promise<unknown> | void;
  onClose: () => void;
}) {
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const { generation } = useViewerScope();
  const corrections = useQuery({
    queryKey: governanceKeys.trackCorrections(generation, trackId),
    queryFn: ({ signal }) => fetchTrackCorrections(trackId, signal),
    select: (response) => response.data,
    gcTime: 0,
    staleTime: 0,
    refetchOnWindowFocus: false,
  });
  const gone = corrections.isError && isHttpFailure(failureOf(corrections.error), 404);
  return (
    <ModalDialog open titleId={titleId} initialFocus={headingRef} className={styles.dialog} onRequestClose={onClose}>
      <div className={styles.content}>
        <h2 id={titleId} ref={headingRef} tabIndex={-1} className={styles.title}>
          修正曲目信息：{trackTitle}
        </h2>
        {corrections.data !== undefined ? (
          <EditFields state={corrections.data} trackId={trackId} focusField={focusField} focusReason={focusReason} refresh={refresh} onClose={onClose} />
        ) : (
          <>
            {corrections.isError ? (
              gone ? <FailureNotice error={corrections.error} messages={trackMessages} /> : <LoadFailure error={corrections.error} messages={trackMessages} onRetry={corrections.refetch} title="无法加载曲目信息" />
            ) : (
              <Skeleton label="正在加载曲目信息…" lines={4} />
            )}
            <div className={styles.actions}>
              <Button onClick={onClose}>关闭</Button>
            </div>
          </>
        )}
      </div>
    </ModalDialog>
  );
}
