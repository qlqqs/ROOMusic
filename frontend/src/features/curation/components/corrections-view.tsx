import { Link } from "@tanstack/react-router";
import { ArrowRight, ChevronRight, FileDiff, FileX, History, MoreHorizontal, RefreshCw, ScanSearch, Split, Undo2, UserPen, type LucideIcon } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { Button, ConfirmDialog, FailureNotice, LinkSegments, MenuButton, Pagination, QueryContent, Skeleton, useMutationToast, useTooltip, VisuallyHidden, type LinkSegment } from "../../../shared/ui";
import { Cover } from "../../catalog";
import type { CorrectionEntryDTO, CorrectionInactiveReason, CorrectionPageDTO, CorrectionState } from "../api/decoders";
import { correctionFieldText, correctionForMatchingOnly, correctionSourceText } from "../curation-text";
import { useCorrections, useRefillCorrection, useRevertCorrections } from "../hooks/use-corrections";
import { CorrectionSourcePopover } from "./correction-source-popover";
import { RevertResult } from "./corrections-row";
import styles from "./matches-tables.module.css";

type CorrectedRelease = CorrectionPageDTO["items"][number];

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
function CorrectionEntry({ entry }: { entry: CorrectionEntryDTO }) {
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
      </span>
    </li>
  );
}

type CorrectionBlockProps = { item: CorrectedRelease; refilling: boolean; refilled: boolean; onRefill: () => void; onRevert: () => void };

/**
 * 一张专辑的修正：标题行一直可见（封面、专辑名链到这一版、艺人、项数与展开按钮、重新修正与撤销）；逐项的修正前后默认收起，展开后才挂载。
 * 翻页或切换分段时块按发行重新挂载，回到收起。
 */
function CorrectionBlock({ item, refilling, refilled, onRefill, onRevert }: CorrectionBlockProps) {
  const [open, setOpen] = useState(false);
  const entriesId = useId();
  const title = item.title === "" ? "（无标题）" : item.title;
  const active = item.fields.some((entry) => entry.active);
  const count = formatCount(item.fields.length);
  return (
    <li className={styles.block} data-inactive={active ? undefined : ""}>
      <div className={styles.blockHead}>
        <span className={styles.blockCover} aria-hidden="true">
          <Cover artwork={item.artwork} title={title} variant="card" />
        </span>
        <p className={styles.blockTitle}>
          <Link to="/albums/$groupId" params={{ groupId: item.group_id }} search={{ release: item.release_id }}>
            {title}
          </Link>
          {item.artist === "" ? null : <span className={styles.sub}>{item.artist}</span>}
        </p>
        <button
          type="button"
          className={styles.blockToggle}
          aria-expanded={open}
          aria-controls={open ? entriesId : undefined}
          aria-label={`《${title}》的 ${count} 项修正`}
          onClick={() => setOpen((value) => !value)}
        >
          <span className={styles.blockCount} aria-hidden="true">
            {count} 项
          </span>
          <ChevronRight size={16} aria-hidden="true" className={styles.blockChevron} />
        </button>
        <span className={styles.actions}>
          <Button
            variant="icon"
            icon={<RefreshCw size={16} />}
            label={`重新修正《${title}》所在的目录`}
            tooltip="重新修正此专辑所在的目录"
            busy={refilling}
            disabled={refilled}
            onClick={onRefill}
          />
          {active ? <Button variant="icon" icon={<Undo2 size={16} />} label={`撤销《${title}》的模型修正`} tooltip="撤销此专辑的模型修正" onClick={onRevert} /> : null}
        </span>
      </div>
      {open ? (
        <ul id={entriesId} className={styles.entries}>
          {item.fields.map((entry) => (
            <CorrectionEntry key={`${entry.operation_id}:${entry.track_id ?? ""}:${entry.field}:${entry.after}`} entry={entry} />
          ))}
        </ul>
      ) : null}
    </li>
  );
}

/**
 * “外部匹配 › 模型修正”（ADR 0010 第 3 节）：模型只依据本地文件名、目录和标签进行修正，每个值都已核对来源。按专辑分块，
 * 每块默认收起，展开后列出逐项的修正前后；出处在每项的浮层里。分段“生效中”（至少一项仍生效）与“已不再生效”写进地址（state），计数来自 summary。
 * 每块可以重新修正所在的目录、撤销这张的修正；“重试搁置的目录”和“撤销全部模型修正”在“更多操作”菜单里。
 */
export function CorrectionsView({ state, page, refresh }: { state: CorrectionState; page: number; refresh: () => void }) {
  const corrections = useCorrections(page, state);
  const revert = useRevertCorrections(refresh);
  const refill = useRefillCorrection();
  useMutationToast(refill, { success: "已重新加入待修正队列，模型稍后将重新修正此目录。" });
  const [target, setTarget] = useState<CorrectedRelease | "all" | null>(null);
  const summary = corrections.data?.summary;
  const segments: LinkSegment[] = (["active", "inactive"] as const).map((key) => {
    const label = key === "active" ? "生效中" : "已不再生效";
    const count = summary === undefined ? null : formatCount(summary[key]);
    return { key, label, count, current: state === key, accessibleName: count === null ? label : `${label}，${count} 张` };
  });
  const confirmRevert = (next: CorrectedRelease | "all") => {
    revert.reset();
    revert.renew();
    setTarget(next);
  };
  return (
    <div className={styles.pane}>
      <div className={styles.toolbar}>
        <LinkSegments
          label="模型修正的状态"
          variant="segments"
          items={segments}
          renderLink={(item, props) => <Link to="/matches" search={{ tab: "corrections", state: item.key === "inactive" ? "inactive" : undefined }} activeOptions={{ explicitUndefined: true }} {...props} />}
        />
        <p className={styles.hint}>模型只依据本地文件名、目录和标签进行修正，每个值都已核对来源。</p>
        <span className={styles.toolbarEnd}>
          <MenuButton
            label="模型修正的更多操作"
            iconOnly
            icon={<MoreHorizontal size={18} />}
            actions={[
              { id: "revert-all", label: "撤销全部模型修正", danger: true, disabled: summary === undefined || summary.active === 0, onSelect: () => confirmRevert("all") },
            ]}
          />
        </span>
      </div>
      {revert.isSuccess && target === null ? <RevertResult reverted={revert.data.data.reverted} skipped={revert.data.data.skipped} /> : null}
      <QueryContent query={corrections} loading={<Skeleton label="正在加载模型修正…" lines={4} />}>
        {(data) =>
          data.items.length === 0 ? (
            <p className={styles.muted}>{state === "active" ? "模型还没有修正过专辑。" : "没有已失效的修正。"}</p>
          ) : (
            <ul className={styles.blocks} aria-busy={corrections.isPlaceholderData}>
              {data.items.map((item) => (
                <CorrectionBlock
                  key={item.release_id}
                  item={item}
                  refilling={refill.isPending && refill.variables === item.release_id}
                  refilled={refill.isSuccess && refill.variables === item.release_id}
                  onRefill={() => refill.mutate(item.release_id)}
                  onRevert={() => confirmRevert(item)}
                />
              ))}
            </ul>
          )
        }
      </QueryContent>
      {corrections.data === undefined ? null : (
        <Pagination
          label="模型修正分页"
          page={corrections.data.pagination.page}
          pageCount={pageCountOf(corrections.data.pagination.total, corrections.data.pagination.page_size)}
          renderLink={(targetPage, props) => <Link from="/matches" to="/matches" search={(previous) => ({ ...previous, page: targetPage > 1 ? targetPage : undefined })} {...props} />}
        />
      )}
      <ConfirmDialog
        open={target !== null}
        title={target === "all" ? "撤销全部模型修正？" : target === null ? "撤销此专辑的模型修正？" : `撤销《${target.title}》的模型修正？`}
        confirmLabel="撤销"
        pending={revert.isPending}
        error={revert.isError ? <FailureNotice error={revert.error} context="write" /> : undefined}
        onConfirm={() => {
          if (target === null) return;
          revert.mutate(target === "all" ? { scope: "all" } : { scope: "release", releaseId: target.release_id }, { onSuccess: () => setTarget(null) });
        }}
        onCancel={() => {
          setTarget(null);
          if (!revert.isPending) revert.reset();
        }}
      >
        <p>
          {target === "all"
            ? "撤销模型修正写入的值，恢复为扫描结果（之后由外部信息或人工修正接管的值保留）。"
            : "撤销模型为此专辑写入的值，恢复为扫描结果；同一目录中其他专辑的修正保留。"}
        </p>
        <p className={styles.muted}>撤销后，相同的值不会再自动写入；需要时可以在“曲库 › 记录 › 已忽略”中取消忽略。</p>
      </ConfirmDialog>
    </div>
  );
}
