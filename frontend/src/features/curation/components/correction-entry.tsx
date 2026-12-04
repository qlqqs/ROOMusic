import { ArrowRight, FileDiff, FileX, History, type LucideIcon, ScanSearch, Split, Undo2, UserPen } from "lucide-react";
import type { ReactNode } from "react";
import { useTooltip, VisuallyHidden } from "../../../shared/ui";
import type { CorrectionEntryDTO, CorrectionInactiveReason } from "../api/decoders";
import { correctionFieldText, correctionForMatchingOnly, correctionSourceText } from "../curation-text";
import { CorrectionSourcePopover } from "./correction-source-popover";
import styles from "./correction-entry.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 艺人字段前后文字相同，是把署名按原文的分隔符拆成了几位艺人。 */
function splitOnly(entry: CorrectionEntryDTO): boolean {
  return entry.before === entry.after && (entry.field === "album_artist" || entry.field === "artist");
}

/** 不再生效的每种原因各用一个图标，提示只写这一条自己的原因。 */
const inactiveReasons: Record<CorrectionInactiveReason, { icon: LucideIcon; text: string }> = {
  reverted: { icon: Undo2, get text() { return messagesFor(curationMessages).inactiveReverted; } },
  manual: { icon: UserPen, get text() { return messagesFor(curationMessages).inactiveManual; } },
  local_changed: { icon: FileDiff, get text() { return messagesFor(curationMessages).inactiveLocalChanged; } },
  basis_invalid: { icon: FileX, get text() { return messagesFor(curationMessages).inactiveBasisInvalid; } },
  superseded: { icon: History, get text() { return messagesFor(curationMessages).inactiveSuperseded; } },
};

function inactiveText(entry: CorrectionEntryDTO): string {
  const m = messagesFor(curationMessages);
  return entry.inactive_reason === null ? m.noLongerActive : m.noLongerActiveBecause(inactiveReasons[entry.inactive_reason].text);
}

function InactiveMark({ entry }: { entry: CorrectionEntryDTO }) {
  const Icon = entry.inactive_reason === null ? History : inactiveReasons[entry.inactive_reason].icon;
  return (
    <MarkIcon tip={inactiveText(entry)}>
      <Icon size={14} aria-hidden="true" />
    </MarkIcon>
  );
}

/** 一项修正的读屏名：字段、修正前后、是否只供识别、是否仍生效，以及出处。 */
function entryDescription(entry: CorrectionEntryDTO): string {
  const m = messagesFor(curationMessages);
  const field = correctionFieldText(entry);
  const change =
    entry.before === ""
      ? m.changeSet(field, entry.after)
      : entry.before === entry.after
        ? m.changeSame(field, entry.after, splitOnly(entry))
        : m.changeFromTo(field, entry.before, entry.after);
  const notes = [correctionForMatchingOnly(entry.field) ? m.matchingOnly : "", entry.active ? "" : inactiveText(entry), ...entry.sources.map((source) => m.sourceOf(correctionSourceText(source)))].filter((part) => part !== "");
  return [change, ...notes].join(m.itemJoin);
}

function MarkIcon({ tip, children }: { tip: string; children: ReactNode }) {
  const tooltip = useTooltip(tip);
  return (
    <span className={styles.markIcon} {...tooltip.triggerProps}>
      {children}
      {tooltip.tooltip}
    </span>
  );
}

/** 一项修正：字段名、修正前（空或与修正后相同时不写，划掉）→ 修正后；右侧是拆分署名、只供识别、不再生效原因的标记与出处按钮。 */
export function CorrectionEntry({ entry, action }: { entry: CorrectionEntryDTO; action?: ReactNode }) {
  const m = useMessages(curationMessages);
  const field = correctionFieldText(entry);
  return (
    <li className={styles.entry} data-inactive={entry.active ? undefined : ""}>
      <span className={styles.entryLabel} aria-hidden="true">
        {field}
      </span>
      <span className={styles.change} aria-hidden="true">
        {entry.before === "" || entry.before === entry.after ? null : (
          <>
            <span className={styles.before}>{entry.before}</span>
            <ArrowRight size={13} className={styles.arrow} />
          </>
        )}
        <span className={styles.after}>{entry.after}</span>
      </span>
      <VisuallyHidden>{entryDescription(entry)}</VisuallyHidden>
      <span className={styles.entryMarks}>
        {splitOnly(entry) ? (
          <MarkIcon tip={m.splitTip}>
            <Split size={14} aria-hidden="true" />
          </MarkIcon>
        ) : null}
        {correctionForMatchingOnly(entry.field) ? (
          <MarkIcon tip={m.matchingOnly}>
            <ScanSearch size={14} aria-hidden="true" />
          </MarkIcon>
        ) : null}
        {entry.active ? null : <InactiveMark entry={entry} />}
        <CorrectionSourcePopover label={m.fieldSource(field)} sources={entry.sources} value={entry.after} />
        {action}
      </span>
    </li>
  );
}
