import { Link } from "@tanstack/react-router";
import { Bot, ChevronRight, CircleHelp, Image, Link2, MessageSquare, Music, PencilLine, Sparkles, Undo2 } from "lucide-react";
import { type ReactNode, useId, useRef, useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, Disclosure, FactList, FailureNotice, QueryContent, Skeleton, useMutationToast, VisuallyHidden } from "../../../shared/ui";
import type { OperationGroupDTO, OperationItemDTO } from "../api/decoders";
import { changeLines, notRevertibleReason, operationOriginLabel, operationTypeLabel } from "../change-summary";
import { useOperationGroups, useRevertOperationBatch } from "../hooks/use-operations";
import type { ReleaseCommands, ReleaseTarget } from "../hooks/use-release-commands";
import { useRevertFlow } from "../hooks/use-revert-flow";
import { releaseFieldLabel, trackFieldLabel } from "../labels";
import { ReleaseCommandNotice } from "./release-command-notice";
import { RevertOperationDialog } from "./revert-operation-dialog";
import styles from "./release-history.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

/**
 * 一组的说法：只有一条时同操作记录页；一批时按组内的类型（条数多的在前），最多写两种，更多时加“等”。
 * 同一批里专辑与曲目的自动补全合成一种说法。没有类型信息时按来源。
 */
function groupTitle(group: OperationGroupDTO): string {
  const m = messagesFor(governanceMessages);
  if (group.item !== undefined && group.item !== null) return operationTypeLabel(group.item);
  const types = group.types ?? (group.type === "mixed" ? [] : [{ type: group.type, count: group.count }]);
  const kinds = new Set(types.map((entry) => entry.type));
  const labels: string[] = [];
  for (const { type } of types) {
    const label = (type === "track_auto_correction" || type === "release_auto_correction") && kinds.has("track_auto_correction") && kinds.has("release_auto_correction") ? m.rhAutoBoth : operationTypeLabel({ type, changes: null });
    if (!labels.includes(label)) labels.push(label);
  }
  if (labels.length === 0) return group.origin?.source === "curation" ? m.rhCuration : m.rhBatch;
  return labels.length <= 2 ? labels.join(m.listJoin) : m.rhMore(labels.slice(0, 2).join(m.listJoin));
}

/** 时间线上的图标：自动补歌词、封面、对上外部资料各有图标；模型、管家、人工修改、其余自动整理各一个。 */
function groupIcon(group: OperationGroupDTO): ReactNode {
  if (group.type === "track_external_lyrics") return <Music size={13} />;
  if (group.type === "release_external_artwork") return <Image size={13} />;
  if (group.type === "external_link") return <Link2 size={13} />;
  if (group.type === "model_correction" || group.origin?.provider_kind === "model") return <Bot size={13} />;
  if (group.origin?.source === "chat" || group.origin?.source === "mcp") return <MessageSquare size={13} />;
  if (group.origin?.source === "curation") return <Sparkles size={13} />;
  if (group.origin?.source === "other") return <CircleHelp size={13} />;
  return <PencilLine size={13} />;
}

/** 字段名：首数已经说明是曲目，曲目字段去掉“曲目”前缀。 */
function fieldLabel(entry: OperationGroupDTO["field_summary"][number]): string {
  const m = messagesFor(governanceMessages);
  return entry.target === "track" ? m.stripTrackPrefix(trackFieldLabel(entry.field)) : releaseFieldLabel(entry.field);
}

/** 字段名列表：最多写四个，更多时写“等 N 个”。 */
function fieldList(entries: readonly OperationGroupDTO["field_summary"][number][]): string {
  const m = messagesFor(governanceMessages);
  const names = [...new Set(entries.map(fieldLabel))];
  return names.length <= 4 ? names.join(m.listJoin) : m.rhFieldsMore(names.slice(0, 4).join(m.listJoin), formatCount(names.length));
}

/** 展开后的细节：一条时写改了什么（同操作记录页）；一批时专辑字段合成一行、曲目字段按首数各一行，写了但页面仍显示原来值的字段另起一行。 */
function GroupDetail({ group }: { group: OperationGroupDTO }) {
  const m = useMessages(governanceMessages);
  const item = group.item ?? null;
  if (item !== null) {
    const basis = item.origin?.source === "curation" && item.origin.basis !== undefined && item.origin.basis !== null && item.origin.basis !== "" ? item.origin.basis : null;
    return (
      <div className={styles.detail}>
        <ul className={styles.lines}>
          {changeLines(item).map((line, index) => (
            <li key={index}>{line}</li>
          ))}
        </ul>
        {basis === null ? null : <p className={styles.quiet}>{m.basis(basis)}</p>}
      </div>
    );
  }
  const shownRelease = group.field_summary.filter((entry) => entry.target === "release" && entry.shown_count > 0);
  const shownTracks = group.field_summary.filter((entry) => entry.target === "track" && entry.shown_count > 0);
  const hidden = group.field_summary.filter((entry) => entry.shown_count < entry.count);
  return (
    <div className={styles.detail}>
      {shownRelease.length + shownTracks.length === 0 ? null : (
        <FactList
          items={[
            ...(shownRelease.length === 0 ? [] : [{ label: m.rhAlbum, value: fieldList(shownRelease) }]),
            ...shownTracks.map((entry) => ({ key: entry.field, label: fieldLabel(entry), value: m.tracksCount(formatCount(entry.shown_count)) })),
          ]}
        />
      )}
      {hidden.length === 0 ? null : <p className={styles.quiet}>{m.rhHiddenFields(fieldList(hidden))}</p>}
    </div>
  );
}

type RevertRequest = { kind: "item"; item: OperationItemDTO } | { kind: "batch"; group: OperationGroupDTO };

function GroupEntry({ group, onRevert }: { group: OperationGroupDTO; onRevert: (request: RevertRequest) => void }) {
  const m = useMessages(governanceMessages);
  const [open, setOpen] = useState(false);
  const detailId = useId();
  const item = group.item ?? null;
  const title = groupTitle(group);
  const when = formatDateTime(group.created_at);
  const gap = when.indexOf(" ");
  const who = operationOriginLabel(group.origin) ?? group.actor.username;
  const blocked = item !== null ? notRevertibleReason(item) : group.revertable ? null : (group.not_revertible_reason ?? m.cannotUndo);
  const revertLabel = item !== null || group.count === 1 ? m.undoLabel(title) : m.rhUndoBatchLabel(title, formatCount(group.count));
  return (
    <li className={styles.entry} data-reverted={item?.reverted_by ? "" : undefined}>
      <span className={styles.time}>
        {gap < 0 ? when : when.slice(gap + 1)}
        {gap < 0 ? null : <small>{when.slice(5, gap)}</small>}
      </span>
      <span className={styles.rail} aria-hidden="true">
        <span className={styles.dot} data-kind={group.origin?.provider_kind === "model" || group.type === "model_correction" ? "model" : undefined}>
          {groupIcon(group)}
        </span>
      </span>
      <div className={styles.body}>
        <button type="button" className={styles.summary} aria-expanded={open} aria-controls={open ? detailId : undefined} onClick={() => setOpen((value) => !value)}>
          <span className={styles.title}>{title}</span>
          {group.count > 1 ? <span className={styles.count}>{m.entriesCount(formatCount(group.count))}</span> : null}
          <ChevronRight size={13} aria-hidden="true" className={styles.chevron} />
          <VisuallyHidden>{m.timeSuffix(formatDateTime(group.created_at))}</VisuallyHidden>
        </button>
        <span className={styles.who}>{who}</span>
        {open ? (
          <div id={detailId}>
            <GroupDetail group={group} />
          </div>
        ) : null}
      </div>
      <span className={styles.act}>
        <Button
          variant="icon"
          icon={<Undo2 size={16} />}
          label={revertLabel}
          tooltip={blocked === null ? revertLabel : blocked === m.cannotUndo ? blocked : m.cannotUndoReason(blocked)}
          disabled={blocked !== null}
          onClick={() => onRevert(item !== null ? { kind: "item", item } : { kind: "batch", group })}
        />
      </span>
    </li>
  );
}

/**
 * 展开之后才挂载（Disclosure 折叠时不渲染内容），请求也在展开之后才发出：这个版本和这张专辑最近几批修改，按批合并成时间线，
 * 一批一行，点开看改了什么；撤销是行尾图标（一条走原来的确认框，一批整批撤销）。更早的在操作记录页。
 */
function HistoryBody({ releaseId, groupId, onRevert }: { releaseId: string; groupId: string; onRevert: (request: RevertRequest) => void }) {
  const m = useMessages(governanceMessages);
  const groups = useOperationGroups(releaseId, groupId);
  return (
    <QueryContent query={groups} loading={<Skeleton label={m.rhLoading} lines={3} />}>
      {({ items, total }) =>
        total === 0 ? (
          <p>{m.rhEmpty}</p>
        ) : (
          <>
            <ol className={styles.timeline} aria-label={m.rhHistory}>
              {items.map((group) => (
                <GroupEntry key={group.batch_id ?? group.item?.id ?? group.created_at} group={group} onRevert={onRevert} />
              ))}
            </ol>
            <p className={styles.more}>
              {total > items.length ? <span>{m.rhOlder(formatCount(total - items.length))}</span> : null}
              <Link to="/settings/operations" search={{ release: releaseId, group: groupId }}>
                {m.rhAll}
              </Link>
            </p>
          </>
        )
      }
    </QueryContent>
  );
}

type ReleaseHistoryProps = {
  release: ReleaseTarget;
  /** 版本现在所在的专辑：它的记录（默认版本的设定）和这个版本自己的记录一起列出。 */
  groupId: string;
  /** 撤销的命令：页面持有（撤销归组之后页面会换到另一个专辑组，详情组件重新挂载，结果提示仍要留在页面上）。 */
  commands: ReleaseCommands;
  /** 整批撤销之后刷新页面数据（版本详情等）；由 app 组合。 */
  refresh: () => void;
};

/**
 * 专辑详情（管理员）底部折叠的“修改记录”：这个版本和这张专辑最近几批修改的时间线（同一批合成一行），可撤销的有撤销图标，
 * 另有到“全部记录”的链接（带同样的两个筛选）。单条撤销走原来的确认对话框与结果提示（放在折叠区块外面，收起或换专辑组后仍看得到）；
 * 整批撤销先确认，写明条数与范围，结果就近提示。换版本时（key）回到折叠。
 */
export function ReleaseHistory({ release, groupId, commands, refresh }: ReleaseHistoryProps) {
  const m = useMessages(governanceMessages);
  const summaryRef = useRef<HTMLElement>(null);
  const revert = useRevertFlow(commands, summaryRef);
  const batch = useRevertOperationBatch(release.id, refresh);
  // 整批撤销的结果弹在顶部；失败留在确认对话框里。
  useMutationToast(batch, {
    success: (data) => m.rhBatchDone(formatCount(data.reverted), data.skipped > 0 ? formatCount(data.skipped) : null),
    failure: false,
  });
  const [pendingBatch, setPendingBatch] = useState<OperationGroupDTO | null>(null);
  const onRevert = (request: RevertRequest) => {
    if (request.kind === "item") revert.open(request.item);
    else {
      batch.reset();
      setPendingBatch(request.group);
    }
  };
  return (
    <div className={styles.history}>
      <ReleaseCommandNotice state={commands.state} releaseId={release.id} hideFailure={revert.target !== null} onRetry={() => commands.retry()} />
      <Disclosure title={m.rhHistory} summaryRef={summaryRef}>
        <HistoryBody releaseId={release.id} groupId={groupId} onRevert={onRevert} />
      </Disclosure>
      <RevertOperationDialog item={revert.target} current={release} commands={commands} onClose={revert.close} />
      <ConfirmDialog
        open={pendingBatch !== null}
        title={pendingBatch === null ? "" : m.rhBatchConfirm(groupTitle(pendingBatch))}
        confirmLabel={m.rhUndoBatch}
        pending={batch.isPending}
        error={batch.isError ? <FailureNotice error={batch.error} context="write" /> : undefined}
        onCancel={() => setPendingBatch(null)}
        onConfirm={() => {
          if (pendingBatch?.batch_id === null || pendingBatch === null) return;
          batch.mutate(pendingBatch.batch_id, { onSuccess: () => setPendingBatch(null) });
        }}
      >
        <p>{m.rhBatchBody(formatCount(pendingBatch?.count ?? 0))}</p>
      </ConfirmDialog>
    </div>
  );
}
