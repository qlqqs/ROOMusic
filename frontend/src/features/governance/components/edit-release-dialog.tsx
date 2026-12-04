import { PencilLine, TriangleAlert, Wand } from "lucide-react";
import { autoValueShown, sourceName } from "../change-summary";
import { type RefObject, useEffect, useId, useMemo, useRef, useState } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, FieldError, LoadFailure, ModalDialog, Notice, Segmented, Skeleton, StatusTag, TextField } from "../../../shared/ui";
import type { CorrectableField, CorrectionFieldDTO, CorrectionStateDTO } from "../api/decoders";
import { confirmScanDraft, type DraftEdits, draftOf, type FieldDraft, type FieldMode, planChanges } from "../field-draft";
import { useReleaseCorrections } from "../hooks/use-release-corrections";
import type { ReleaseCommands, ReleaseTarget } from "../hooks/use-release-commands";
import { canBeEmpty, correctionFieldLabels, displayValue } from "../labels";
import styles from "./edit-release-dialog.module.css";
import { AlbumTypeInput } from "./album-type-input";
import { GenreTagsInput } from "./genre-tags-input";
import { governanceFailureMessages } from "./governance-messages";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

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
  /** 这次修改会改变这个字段（现在显示的值被替换，划掉）。 */
  changed: boolean;
  error: string | null;
  disabled: boolean;
  onChange: (draft: FieldDraft) => void;
};

const modeLabels: Readonly<Record<FieldMode, string>> = {
  get scan() { return messagesFor(governanceMessages).modeScan; },
  get custom() { return messagesFor(governanceMessages).modeCustom; },
  get empty() { return messagesFor(governanceMessages).modeEmpty; },
};

/** 字段表的分组（只是展示，表单数据与提交不变）；组内按接口给的顺序，没有归组的字段排在“其他”。 */
const fieldGroups: readonly { title: string; fields: readonly CorrectableField[] }[] = [
  { get title() { return messagesFor(governanceMessages).fgName; }, fields: ["title", "album_title", "album_artist"] },
  { get title() { return messagesFor(governanceMessages).fgDate; }, fields: ["year", "release_date", "first_release_date", "country"] },
  { get title() { return messagesFor(governanceMessages).fgLabel; }, fields: ["label", "catalog_number", "barcode", "edition"] },
  { get title() { return messagesFor(governanceMessages).fgClass; }, fields: ["genre", "album_type", "media_type", "source_type"] },
];

function groupFields(fields: readonly CorrectionFieldDTO[]): { title: string; fields: CorrectionFieldDTO[] }[] {
  const m = messagesFor(governanceMessages);
  const grouped = fieldGroups.map((group) => ({ title: group.title, fields: fields.filter((field) => group.fields.includes(field.field)) }));
  const rest = fields.filter((field) => !fieldGroups.some((group) => group.fields.includes(field.field)));
  return [...grouped, { title: m.fgOther, fields: rest }].filter((group) => group.fields.length > 0);
}

/**
 * 字段表的一行：字段名、现在显示的值（被这次修改替换时划掉）、三选一的分段；选“自定义”时下一行展开输入框。扫描结果不确定的字段多一个“确认扫描值”。
 * 页面显示的是自动整理补上的值时（M7 E1；外部值只在本地没有值时显示）：不用人工修正的那一项叫“使用自动补全的值”，值旁标出来源；
 * 这时不出现“确认扫描值”（确认会写一条人工修正，盖掉自动补全的值）。有自动值但被扫描值盖住时与没有自动值相同。
 * 显示的值与扫描值不同时（有人工修正或自动补全），值下面小字写出扫描值。
 */
function FieldEditor({ field, focused, reason, draft, changed, error, disabled, onChange }: FieldEditorProps) {
  const m = useMessages(governanceMessages);
  const ref = useRef<HTMLFieldSetElement>(null);
  useEffect(() => {
    if (!focused) return;
    ref.current?.scrollIntoView({ block: "center" });
    ref.current?.querySelector<HTMLInputElement>("input:checked, input")?.focus({ preventScroll: true });
  }, [focused]);
  const labelId = useId();
  const label = correctionFieldLabels[field.field];
  const modes: FieldMode[] = canBeEmpty(field.field) ? ["scan", "custom", "empty"] : ["scan", "custom"];
  // 已经有修正时不需要“确认”：扫描结论已经被人工结果取代。
  const autoShown = autoValueShown(field);
  const canConfirm = field.uncertain && field.correction === null && !autoShown && draft.mode === "scan";
  // 显示名没有扫描值：不改时按完整原名与版本说明、类型自动得出。
  const derived = field.field === "album_title";
  const modeLabel = (mode: FieldMode) => (mode === "scan" && derived ? m.modeDerived : mode === "scan" && autoShown ? m.modeAuto : modeLabels[mode]);
  const shown = displayValue(field.effective_value, field.field);
  const scanned = displayValue(field.scan_value, field.field);
  const scanDiffers = !derived && (field.correction !== null || autoShown) && scanned !== shown;

  return (
    <fieldset ref={ref} className={styles.field} aria-labelledby={labelId} data-focused={focused ? "" : undefined} data-changed={changed ? "" : undefined} disabled={disabled}>
      <span id={labelId} className={styles.name}>
        {label}
      </span>
      <div className={styles.value}>
        <span className={styles.current} title={shown}>
          {shown}
        </span>
        {derived ? <span className={styles.hint}>{m.erDerived}</span> : null}
        {field.correction === null ? null : (
          <StatusTag tone="accent" icon={<PencilLine size={12} />}>
            {m.manualCorrection}
          </StatusTag>
        )}
        {field.correction === null && autoShown && field.auto !== null ? (
          <StatusTag tone="neutral" icon={<Wand size={12} />}>
            {m.autoFrom(sourceName(field.auto.provider))}
          </StatusTag>
        ) : null}
        {field.uncertain ? (
          <StatusTag tone="outline" icon={<TriangleAlert size={12} />}>
            {m.scanUncertain}
          </StatusTag>
        ) : null}
        {scanDiffers ? <span className={styles.scanned}>{m.scannedInline(scanned)}</span> : null}
      </div>
      <div className={styles.choice}>
        <Segmented labelId={labelId} options={modes.map((mode) => ({ value: mode, label: modeLabel(mode) }))} value={draft.mode} disabled={disabled} onChange={(mode) => onChange({ mode, text: draft.text, list: draft.list })} />
      </div>
      {focused && reason !== null ? (
        <p className={styles.extra} data-kind="reason">
          <TriangleAlert size={13} aria-hidden="true" /> {m.undetermined(reason)}
        </p>
      ) : null}
      {draft.mode === "custom" && field.field === "album_type" ? (
        <div className={styles.extra}>
          <AlbumTypeInput label={m.customLabel(label)} list={draft.list} error={error} onChange={(list) => onChange({ mode: "custom", text: "", list })} />
        </div>
      ) : draft.mode === "custom" && field.field === "genre" ? (
        <div className={styles.extra}>
          <GenreTagsInput label={m.customLabel(label)} list={draft.list} text={draft.text} error={error} onChange={(list, text) => onChange({ mode: "custom", text, list })} />
        </div>
      ) : draft.mode === "custom" ? (
        <div className={styles.extra}>
          <TextField
            label={m.customLabel(label)}
            labelHidden
            value={draft.text}
            error={error}
            autoComplete="off"
            {...(field.field === "year" ? { inputMode: "numeric" as const } : {})}
            onChange={(event) => onChange({ mode: "custom", text: event.target.value, list: draft.list })}
          />
        </div>
      ) : error === null ? null : (
        <div className={styles.extra}>
          <FieldError alert>{error}</FieldError>
        </div>
      )}
      {canConfirm ? (
        <div className={styles.extra}>
          <Button size="sm" onClick={() => onChange(confirmScanDraft(field))}>
            {field.scan_value === null ? m.confirmEmpty : m.confirmScan}
          </Button>
        </div>
      ) : null}
    </fieldset>
  );
}

function summaryOf(changedFields: readonly CorrectableField[], errorCount: number): string {
  const m = messagesFor(governanceMessages);
  if (errorCount > 0) return m.fieldsNeedFix(errorCount);
  if (changedFields.length === 0) return m.noChangesYet;
  return m.willChange(changedFields.map((field) => correctionFieldLabels[field]).join(m.listJoin));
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
  const m = useMessages(governanceMessages);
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
          {groupFields(state.fields).map((group) => (
            <section key={group.title} className={styles.group} aria-label={group.title}>
              <h3 className={styles.groupTitle}>{group.title}</h3>
              {group.fields.map((field) => (
                <FieldEditor
                  key={field.field}
                  field={field}
                  focused={field.field === focusField}
                  reason={field.field === focusField ? focusReason : null}
                  draft={draftOf(field, edits)}
                  changed={planned.fields.includes(field.field)}
                  error={planned.errors[field.field] ?? null}
                  disabled={pending}
                  onChange={(draft) => edit(field.field, draft)}
                />
              ))}
            </section>
          ))}
        </div>
      </DialogBody>
      <DialogFooter
        divided
        notes={
          failed === null ? undefined : failed.uncertain ? (
            <FailureNotice error={failed.error} context="write" messages={governanceFailureMessages} title={m.outcomeUnknown} />
          ) : isHttpFailure(failed.failure, 409, "revision_conflict") ? (
            <Notice tone="warning" title={m.albumChanged}>
              {m.reloadedKept}
            </Notice>
          ) : (
            <FailureNotice error={failed.error} context="write" messages={governanceFailureMessages} title={m.saveFailed} />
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
          {m.cancel}
        </Button>
        <Button variant="primary" busy={pending} disabled={!canSave && !failed?.uncertain} aria-describedby={summaryId} onClick={save}>
          {pending ? m.saving : failed?.uncertain ? m.retrySave : m.saveChanges}
        </Button>
      </DialogFooter>
    </>
  );
}

type EditReleaseFormProps = { focusField: CorrectableField | null; focusReason: string | null; titleId: string; headingRef: RefObject<HTMLHeadingElement | null>; release: ReleaseTarget; commands: ReleaseCommands; onClose: () => void };

function EditReleaseForm({ focusField, focusReason, titleId, headingRef, release, commands, onClose }: EditReleaseFormProps) {
  const m = useMessages(governanceMessages);
  const corrections = useReleaseCorrections(release.id);
  const gone = corrections.isError && isHttpFailure(failureOf(corrections.error), 404);
  const pending = commands.state.status === "pending" && commands.state.command.kind === "correct";
  return (
    <>
      <DialogHeader titleId={titleId} title={m.erTitle} description={m.erDescription} headingRef={headingRef} onClose={() => { commands.dismiss(); onClose(); }} closeDisabled={pending} />
      {corrections.data !== undefined ? (
        <EditFields focusField={focusField} focusReason={focusReason} titleId={titleId} release={release} state={corrections.data} commands={commands} onClose={onClose} />
      ) : (
        <>
          <DialogBody>
            {corrections.isError ? (
              gone ? (
                <FailureNotice error={corrections.error} messages={governanceFailureMessages} />
              ) : (
                <LoadFailure error={corrections.error} messages={governanceFailureMessages} onRetry={corrections.refetch} title={m.erLoadFailed} />
              )
            ) : (
              <Skeleton label={m.erLoading} lines={6} />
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
