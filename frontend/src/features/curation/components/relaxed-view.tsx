import { Link } from "@tanstack/react-router";
import { ChevronRight, Layers, MoreHorizontal } from "lucide-react";
import { useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { formatDateTime } from "../../../shared/lib/time";
import { FailureNotice, LinkSegments, MenuButton, Pagination, QueryContent, Skeleton, StatusTag, useTooltip, VisuallyHidden, type LinkSegment } from "../../../shared/ui";
import { Cover } from "../../catalog";
import type { RelaxedMatchDTO, RelaxedScope } from "../api/decoders";
import { matchConflictText } from "../curation-text";
import { useRelaxedMatchCounts, useRelaxedMatches, useRelaxedRevert } from "../hooks/use-relaxed-matches";
import { RelaxedRevertDialog, RelaxedRevertResult } from "./relaxed-revert";
import styles from "./matches-tables.module.css";

function UncertainMark() {
  const tip = useTooltip("发行存疑：同一发行组中多个发行都匹配，只匹配到发行组");
  return (
    <span className={styles.mark} {...tip.triggerProps}>
      <Layers size={13} aria-hidden="true" />
      <VisuallyHidden>，发行存疑</VisuallyHidden>
      {tip.tooltip}
    </span>
  );
}

/** 一行：封面、专辑名（链到这一版的详情）与艺人、认到哪一级、接受的差异、查询时间；行尾的箭头只是提示整行可以打开。 */
function RelaxedRow({ item }: { item: RelaxedMatchDTO }) {
  const title = item.title === "" ? "（无标题）" : item.title;
  const differences = [...new Set(item.accepted_differences.map(matchConflictText))];
  return (
    <tr className={styles.linkRow}>
      <td className={styles.coverCell}>
        <span className={styles.cover} aria-hidden="true">
          <Cover artwork={item.artwork} title={title} variant="thumb" size={36} />
        </span>
      </td>
      <td className={styles.titleCell}>
        <Link to="/albums/$groupId" params={{ groupId: item.group_id }} search={{ release: item.release_id }} className={styles.rowLink}>
          {title}
        </Link>
        {item.version_uncertain ? <UncertainMark /> : null}
        {item.artist === "" ? null : <span className={styles.sub}>{item.artist}</span>}
      </td>
      <td>
        <StatusTag>{item.level === "release" ? "匹配到发行" : "匹配到发行组"}</StatusTag>
      </td>
      <td>
        {differences.length === 0 ? (
          <span className={styles.muted}>同一发行组中多个发行都匹配</span>
        ) : (
          <span className={styles.tags}>
            {differences.map((difference) => (
              <StatusTag key={difference} tone="accent">
                {difference}
              </StatusTag>
            ))}
          </span>
        )}
      </td>
      <td className={styles.time}>{formatDateTime(item.checked_at)}</td>
      <td className={styles.chevron} aria-hidden="true">
        <ChevronRight size={16} />
      </td>
    </tr>
  );
}

/**
 * “外部匹配 › 放宽匹配”（design 1.7）：程序接受了条码、介质等差异，或同一发行组中多个发行都匹配、只认到组的自动匹配，按查询时间从新到旧；
 * 范围（全部、版本存疑）是写进地址的分段，计数来自计数接口。点专辑名打开这一版逐张核对。整批撤销在行尾的“更多操作”菜单里，
 * 分段进行，确认框写明会留下“不再提出”。scope 与 page 来自地址。
 */
export function RelaxedView({ scope, page, refresh }: { scope: RelaxedScope; page: number; refresh: () => void }) {
  const matches = useRelaxedMatches(scope, page);
  const counts = useRelaxedMatchCounts();
  const revert = useRelaxedRevert(refresh);
  const [target, setTarget] = useState<RelaxedScope | null>(null);
  const data = counts.data;
  const open = (next: RelaxedScope) => {
    revert.reset();
    setTarget(next);
  };
  const segments: LinkSegment[] = (["all", "version_uncertain"] as const).map((key) => {
    const label = key === "all" ? "全部" : "发行存疑";
    const count = data === undefined ? null : formatCount(data[key]);
    return { key, label, count, icon: key === "all" ? undefined : <Layers size={14} />, current: scope === key, accessibleName: count === null ? label : `${label}，${count} 张` };
  });
  return (
    <div className={styles.pane}>
      <div className={styles.toolbar}>
        <LinkSegments
          label="放宽匹配的范围"
          variant="segments"
          items={segments}
          renderLink={(item, props) => <Link to="/matches" search={{ tab: "relaxed", scope: item.key === "version_uncertain" ? "version_uncertain" : undefined }} activeOptions={{ explicitUndefined: true }} {...props} />}
        />
        <p className={styles.hint}>接受了介质、条码等差异，或同一发行组中多个发行都匹配、只匹配到发行组。</p>
        <span className={styles.toolbarEnd}>
          <MenuButton
            label="放宽匹配的更多操作"
            iconOnly
            icon={<MoreHorizontal size={18} />}
            actions={[
              { id: "revert-all", label: data === undefined ? "撤销全部放宽匹配" : `撤销全部放宽匹配（${formatCount(data.all)} 张）`, danger: true, disabled: data === undefined || data.all === 0, onSelect: () => open("all") },
              {
                id: "revert-uncertain",
                label: data === undefined ? "只撤销发行存疑的" : `只撤销发行存疑的（${formatCount(data.version_uncertain)} 张）`,
                danger: true,
                disabled: data === undefined || data.version_uncertain === 0,
                onSelect: () => open("version_uncertain"),
              },
            ]}
          />
        </span>
      </div>
      {counts.isError ? <FailureNotice error={counts.error} context="read" /> : null}
      <RelaxedRevertResult state={revert.state} />
      <QueryContent query={matches} loading={<Skeleton label="正在加载放宽匹配的专辑…" lines={4} />}>
        {(page) =>
          page.items.length === 0 ? (
            <p className={styles.muted}>{scope === "all" ? "没有按放宽规则匹配的专辑。" : "没有发行存疑的专辑。"}</p>
          ) : (
            <div className={styles.tableWrap} aria-busy={matches.isPlaceholderData}>
              <table className={styles.table}>
                <thead>
                  <tr>
                    <th scope="col" className={styles.coverCell}>
                      <VisuallyHidden>封面</VisuallyHidden>
                    </th>
                    <th scope="col">专辑</th>
                    <th scope="col">匹配到</th>
                    <th scope="col">接受的差异</th>
                    <th scope="col" className={styles.time}>
                      查询
                    </th>
                    <th scope="col" className={styles.chevron}>
                      <VisuallyHidden>打开</VisuallyHidden>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {page.items.map((item) => (
                    <RelaxedRow key={item.release_id} item={item} />
                  ))}
                </tbody>
              </table>
            </div>
          )
        }
      </QueryContent>
      {matches.data === undefined ? null : (
        <Pagination
          label="放宽匹配分页"
          page={matches.data.pagination.page}
          pageCount={pageCountOf(matches.data.pagination.total, matches.data.pagination.page_size)}
          renderLink={(targetPage, props) => <Link from="/matches" to="/matches" search={(previous) => ({ ...previous, page: targetPage > 1 ? targetPage : undefined })} {...props} />}
        />
      )}
      <RelaxedRevertDialog
        target={target}
        counts={data}
        state={revert.state}
        onConfirm={() => {
          if (target !== null) revert.start(target);
        }}
        onResume={revert.resume}
        onCancel={() => {
          setTarget(null);
          if (revert.state.phase !== "running") revert.reset();
        }}
      />
    </div>
  );
}
