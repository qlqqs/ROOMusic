import { ArrowRight, FileDiff, FileX, History, ScanSearch, Split, Undo2, UserPen, type LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { useTooltip, VisuallyHidden } from "../../../shared/ui";
import type { CorrectionEntryDTO, CorrectionInactiveReason } from "../api/decoders";
import { correctionFieldText, correctionForMatchingOnly, correctionSourceText } from "../curation-text";
import { CorrectionSourcePopover } from "./correction-source-popover";
import styles from "./correction-entry.module.css";

/** 艺人字段前后文字相同，是把署名按原文的分隔符拆成了几位艺人。 */
function splitOnly(entry: CorrectionEntryDTO): boolean {
  return entry.before === entry.after && (entry.field === "album_artist" || entry.field === "artist");
}

/** 不再生效的每种原因各用一个图标，提示只写这一条自己的原因。 */
const inactiveReasons: Record<CorrectionInactiveReason, { icon: LucideIcon; text: string }> = {
  reverted: { icon: Undo2, text: "已撤销" },
  manual: { icon: UserPen, text: "已有人工修改" },
  local_changed: { icon: FileDiff, text: "本地文字已更改" },
  basis_invalid: { icon: FileX, text: "原有依据已失效" },
  superseded: { icon: History, text: "此目录之后又进行了修正" },
};

function inactiveText(entry: CorrectionEntryDTO): string {
  return entry.inactive_reason === null ? "已不再生效" : `已不再生效：${inactiveReasons[entry.inactive_reason].text}`;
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
  const field = correctionFieldText(entry);
  const change =
    entry.before === ""
      ? `${field}：${entry.after}`
      : entry.before === entry.after
        ? `${field}：${entry.after}（${splitOnly(entry) ? "按原文的分隔符拆分为多位艺人，" : ""}显示不变）`
        : `${field}：${entry.before} 改为 ${entry.after}`;
  const notes = [correctionForMatchingOnly(entry.field) ? "仅用于识别，不更改显示" : "", entry.active ? "" : inactiveText(entry), ...entry.sources.map((source) => `出处 ${correctionSourceText(source)}`)].filter((part) => part !== "");
  return [change, ...notes].join("；");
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
          <MarkIcon tip="按原文的分隔符拆分为多位艺人，显示不变">
            <Split size={14} aria-hidden="true" />
          </MarkIcon>
        ) : null}
        {correctionForMatchingOnly(entry.field) ? (
          <MarkIcon tip="仅用于识别，不更改显示">
            <ScanSearch size={14} aria-hidden="true" />
          </MarkIcon>
        ) : null}
        {entry.active ? null : <InactiveMark entry={entry} />}
        <CorrectionSourcePopover label={`${field}的出处`} sources={entry.sources} value={entry.after} />
        {action}
      </span>
    </li>
  );
}
