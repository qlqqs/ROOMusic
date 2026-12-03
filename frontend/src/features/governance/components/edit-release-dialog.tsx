import { PencilLine, TriangleAlert, Wand } from "lucide-react";
import { autoValueShown, sourceName } from "../change-summary";
import { useEffect, useId, useMemo, useRef, useState, type RefObject } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, LoadFailure, ModalDialog, Notice, Skeleton, StatusTag, TextField } from "../../../shared/ui";
import type { CorrectableField, CorrectionFieldDTO, CorrectionStateDTO } from "../api/decoders";
import { confirmScanDraft, draftOf, planChanges, type DraftEdits, type FieldDraft, type FieldMode } from "../field-draft";
import { useReleaseCorrections } from "../hooks/use-release-corrections";
import type { ReleaseCommands, ReleaseTarget } from "../hooks/use-release-commands";
import { canBeEmpty, correctionFieldLabels, displayValue } from "../labels";
import styles from "./edit-release-dialog.module.css";
import { AlbumTypeInput } from "./album-type-input";
import { GenreTagsInput } from "./genre-tags-input";
import { governanceFailureMessages } from "./governance-messages";

type EditReleaseDialogProps = {
  open: boolean;
  /** 打开后定位到的字段（元数据页点某个字段的铅笔）：滚到它、聚焦它的第一个选项，并用金色框标出；null 时焦点在标题。 */
  focusField?: CorrectableField | null | undefined;
  /** 定位到的字段为什么拿不准（元数据页的原因），写在金框里。 */
  focusReason?: string | null | undefined;
  release: ReleaseTarget;
  commands: ReleaseCommands;
  onClose: () => void;
};

type FieldEditorProps = {
  field: CorrectionFieldDTO;
  focused: boolean;
  reason: string | null;
  draft: FieldDraft;
  error: string | null;
  disabled: boolean;
  onChange: (draft: FieldDraft) => void;
};

const modeLabels: Readonly<Record<FieldMode, string>> = { scan: "使用扫描值", custom: "自定义", empty: "留空" };

/**
 * 一个字段：扫描值与当前显示、三选一与自定义输入。扫描结果不确定的字段多一个“确认扫描值”。
 * 页面显示的是自动整理补上的值时（M7 E1；外部值只在本地没有值时显示）：不用人工修正的那一项叫“使用自动补全的值”，并写出当前显示的值与来源；
 * 这时不出现“确认扫描值”（确认会写一条人工修正，盖掉自动补全的值）。有自动值但被扫描值盖住时与没有自动值相同。
 */
function FieldEditor({ field, focused, reason, draft, error, disabled, onChange }: FieldEditorProps) {
  const ref = useRef<HTMLFieldSetElement>(null);
  useEffect(() => {
    if (!focused) return;
    ref.current?.scrollIntoView({ block: "center" });
    ref.current?.querySelector<HTMLInputElement>("input:checked, input")?.focus({ preventScroll: true });
  }, [focused]);
  const name = useId();
  const label = correctionFieldLabels[field.field];
  const modes: FieldMode[] = canBeEmpty(field.field) ? ["scan", "custom", "empty"] : ["scan", "custom"];
  // 已经有修正时不需要“确认”：扫描结论已经被人工结果取代。
  const autoShown = autoValueShown(field);
  const canConfirm = field.uncertain && field.correction === null && !autoShown && draft.mode === "scan";
  // 显示名没有扫描值：不改时按完整原名与版本说明、类型自动得出。
  const derived = field.field === "album_title";
  const modeLabel = (mode: FieldMode) => (mode === "scan" && derived ? "按原名自动得出" : mode === "scan" && autoShown ? "使用自动补全的值" : modeLabels[mode]);
  const select = (mode: FieldMode) => onChange({ mode, text: draft.text, list: draft.list });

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
          <span className={styles.factLabel}>{derived ? "当前显示" : "扫描值"}</span>
          <span className={styles.factValue}>{displayValue(derived ? field.effective_value : field.scan_value, field.field)}</span>
          {field.uncertain ? (
            <StatusTag tone="outline" icon={<TriangleAlert size={12} />}>
              扫描结果不确定
            </StatusTag>
          ) : null}
        </p>
        {field.correction === null ? (
          field.auto === null || !autoShown ? null : (
            <p className={styles.fact}>
              <span className={styles.factLabel}>当前显示</span>
              <span className={styles.factValue}>{displayValue(field.effective_value, field.field)}</span>
              <StatusTag tone="neutral" icon={<Wand size={12} />}>
                自动补全 · {sourceName(field.auto.provider)}
              </StatusTag>
            </p>
          )
        ) : derived ? null : (
          <p className={styles.fact}>
            <span className={styles.factLabel}>当前显示</span>
            <span className={styles.factValue}>{displayValue(field.effective_value, field.field)}</span>
          </p>
        )}
      </div>
      <div className={styles.modes}>
        {modes.map((mode) => (
          <label key={mode} className={styles.mode}>
            <input type="radio" name={name} checked={draft.mode === mode} onChange={() => select(mode)} />
            {modeLabel(mode)}
          </label>
        ))}
      </div>
      {draft.mode === "custom" && field.field === "album_type" ? (
        <AlbumTypeInput label={`${label}（自定义）`} list={draft.list} error={error} onChange={(list) => onChange({ mode: "custom", text: "", list })} />
      ) : draft.mode === "custom" && field.field === "genre" ? (
        <GenreTagsInput label={`${label}（自定义）`} list={draft.list} text={draft.text} error={error} onChange={(list, text) => onChange({ mode: "custom", text, list })} />
      ) : draft.mode === "custom" ? (
        <TextField
          label={`${label}（自定义）`}
          value={draft.text}
          error={error}
          autoComplete="off"
          {...(field.field === "year" ? { inputMode: "numeric" as const } : {})}
          onChange={(event) => onChange({ mode: "custom", text: event.target.value, list: draft.list })}
        />
      ) : error === null ? null : (
        <p role="alert">{error}</p>
      )}
      {canConfirm ? (
        <div className={styles.confirm}>
          <Button onClick={() => onChange(confirmScanDraft(field))}>
            {field.scan_value === null ? "确认为空" : "确认扫描值"}
          </Button>
        </div>
      ) : null}
    </fieldset>
  );
}

function summaryOf(changedFields: readonly CorrectableField[], errorCount: number): string {
  if (errorCount > 0) return `有 ${errorCount} 个字段需要修正后才能保存。`;
  if (changedFields.length === 0) return "还没有修改任何字段。";
  return `将修改：${changedFields.map((field) => correctionFieldLabels[field]).join("、")}。`;
}

type EditFieldsProps = {
  titleId: string;
  focusField: CorrectableField | null;
  focusReason: string | null;
  release: ReleaseTarget;
  state: CorrectionStateDTO;
  commands: ReleaseCommands;
  onClose: () => void;
};

function EditFields({ focusField, focusReason, release, state, commands, onClose }: EditFieldsProps) {
  const summaryId = useId();
  const [edits, setEdits] = useState<DraftEdits>({});
  const planned = useMemo(() => planChanges(state, edits), [state, edits]);
  const errorCount = Object.keys(planned.errors).length;
  const commandState = commands.state;
  const pending = commandState.status === "pending" && commandState.command.kind === "correct";
  const failed = commandState.status === "failed" && commandState.command.kind === "correct" && commandState.command.release.id === release.id ? commandState : null;
  const canSave = planned.fields.length > 0 && errorCount === 0;

  const edit = (name: CorrectableField, draft: FieldDraft) => setEdits((current) => ({ ...current, [name]: draft }));
  const save = () => {
    if (failed?.uncertain) {
      commands.retry({ onSucceeded: onClose });
      return;
    }
    commands.submit({ kind: "correct", release, revision: state.revision, changes: planned.changes, fields: planned.fields }, { onSucceeded: onClose });
  };

  return (
    <>
      <DialogBody>
      <div className={styles.fields}>
        {state.fields.map((field) => (
          <FieldEditor
            key={field.field}
            field={field}
            focused={field.field === focusField}
            reason={field.field === focusField ? focusReason : null}
            draft={draftOf(field, edits)}
            error={planned.errors[field.field] ?? null}
            disabled={pending}
            onChange={(draft) => edit(field.field, draft)}
          />
        ))}
      </div>
      </DialogBody>
      <DialogFooter
        divided
        notes={
          failed === null ? undefined : failed.uncertain ? (
            <FailureNotice error={failed.error} context="write" messages={governanceFailureMessages} title="无法确认结果" />
          ) : isHttpFailure(failed.failure, 409, "revision_conflict") ? (
            <Notice tone="warning" title="此专辑已被修改">
              已重新加载，你的输入已保留，请核对后再保存。
            </Notice>
          ) : (
            <FailureNotice error={failed.error} context="write" messages={governanceFailureMessages} title="无法保存" />
          )
        }
        status={
          <p id={summaryId} aria-live="polite">
            {summaryOf(planned.fields, errorCount)}
          </p>
        }
      >
        <Button
          onClick={() => {
            commands.dismiss();
            onClose();
          }}
          disabled={pending}
        >
          取消
        </Button>
        <Button variant="primary" busy={pending} disabled={!canSave && !failed?.uncertain} aria-describedby={summaryId} onClick={save}>
          {pending ? "正在保存…" : failed?.uncertain ? "重试保存" : "保存修改"}
        </Button>
      </DialogFooter>
    </>
  );
}

type EditReleaseFormProps = { focusField: CorrectableField | null; focusReason: string | null; titleId: string; headingRef: RefObject<HTMLHeadingElement | null>; release: ReleaseTarget; commands: ReleaseCommands; onClose: () => void };

function EditReleaseForm({ focusField, focusReason, titleId, headingRef, release, commands, onClose }: EditReleaseFormProps) {
  const corrections = useReleaseCorrections(release.id);
  const gone = corrections.isError && isHttpFailure(failureOf(corrections.error), 404);
  const pending = commands.state.status === "pending" && commands.state.command.kind === "correct";
  return (
    <>
      <DialogHeader titleId={titleId} title="编辑发行信息" headingRef={headingRef} onClose={() => { commands.dismiss(); onClose(); }} closeDisabled={pending} />
      {corrections.data !== undefined ? (
        <EditFields focusField={focusField} focusReason={focusReason} titleId={titleId} release={release} state={corrections.data} commands={commands} onClose={onClose} />
      ) : (
        <>
          <DialogBody>
            {corrections.isError ? (
              gone ? (
                <FailureNotice error={corrections.error} messages={governanceFailureMessages} />
              ) : (
                <LoadFailure error={corrections.error} messages={governanceFailureMessages} onRetry={corrections.refetch} title="无法加载发行信息" />
              )
            ) : (
              <Skeleton label="正在加载发行信息…" lines={6} />
            )}
          </DialogBody>
        </>
      )}
    </>
  );
}

/**
 * 编辑发行信息（管理员）：页面上显示的发行字段各自三选一——使用扫描值、自定义、留空（标题、显示名与专辑艺人不能留空）。
 * 只提交动过且确有变化的字段，带上读取时的人工修改版本号。409 时对话框保持打开、草稿保留并重新载入最新状态；
 * 结果不确定时“保存”变成用同一个幂等键“重试保存”；成功后对话框关闭，页面上的提示给出“撤销”。
 */
export function EditReleaseDialog({ open, focusField = null, focusReason = null, release, commands, onClose }: EditReleaseDialogProps) {
  const titleId = useId();
  // 初始焦点在标题上：读取状态时对话框里没有别的稳定的可聚焦元素，内容换成字段之后焦点也不会丢。
  const headingRef = useRef<HTMLHeadingElement>(null);
  const pending = commands.state.status === "pending" && commands.state.command.kind === "correct";
  return (
    <ModalDialog
      open={open}
      titleId={titleId}
      initialFocus={headingRef}
      size="lg"
      onRequestClose={() => {
        if (!pending) onClose();
      }}
    >
      <EditReleaseForm focusField={focusField} focusReason={focusReason} titleId={titleId} headingRef={headingRef} release={release} commands={commands} onClose={onClose} />
    </ModalDialog>
  );
}
