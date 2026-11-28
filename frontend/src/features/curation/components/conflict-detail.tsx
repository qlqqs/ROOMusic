import { Link } from "@tanstack/react-router";
import { Check, ChevronDown, ChevronRight, ExternalLink, Folder, RotateCcw } from "lucide-react";
import { Fragment, useState } from "react";
import { failureOf } from "../../../shared/api";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, FailureNotice, IconLink, Notice, Skeleton, StatusTag, VisuallyHidden } from "../../../shared/ui";
import { Cover, useRelease } from "../../catalog";
import { sourceName } from "../../governance";
import type { MatchCandidateDTO, ReleaseMatchResultDTO } from "../api/decoders";
import { conflictReasonText } from "../curation-text";
import { useRecheckRelease, useReleaseMatchResults } from "../hooks/use-curation";
import { useSelectMatchCandidate } from "../hooks/use-match-decisions";
import { ConflictCategoryIcon } from "./conflict-category-icon";
import type { ConflictItem } from "./conflicts-view";
import styles from "./conflict-detail.module.css";

type Local = { title: string; artist: string; trackCount: number | null };

type CandidateGroup = { key: string; title: string; artist: string; candidates: MatchCandidateDTO[]; matches: boolean };

const sameText = (left: string, right: string) => left.trim().toLocaleLowerCase() === right.trim().toLocaleLowerCase();

/**
 * 候选按“标题 + 艺人”归成组（同一张专辑的几个版本），保持组首次出现的顺序；有和本地曲数相同的版本的组排在前面。
 * 本地曲数还没读到时不调整顺序。
 */
function groupCandidates(candidates: readonly MatchCandidateDTO[], trackCount: number | null): CandidateGroup[] {
  const groups = new Map<string, CandidateGroup>();
  for (const candidate of candidates) {
    const key = `${candidate.title}\u0000${candidate.artist}`;
    const group = groups.get(key) ?? { key, title: candidate.title, artist: candidate.artist, candidates: [], matches: false };
    group.candidates.push(candidate);
    if (trackCount !== null && candidate.track_count === trackCount) group.matches = true;
    groups.set(key, group);
  }
  const ordered = [...groups.values()];
  return [...ordered.filter((group) => group.matches), ...ordered.filter((group) => !group.matches)];
}

/** 组里一个版本的说明：目录号或条码，用来区分同名的几版；都没有时是短的外部编号。 */
function versionLabel(candidate: MatchCandidateDTO): string {
  const catalog = candidate.catalog_numbers?.filter((value) => value !== "") ?? [];
  if (catalog.length > 0) return catalog.join("、");
  if (candidate.barcode !== "") return candidate.barcode;
  return candidate.external_id.slice(0, 8);
}

const distinct = (values: readonly string[]) => [...new Set(values.filter((value) => value !== ""))];

/** 候选的读屏名：标题、艺人、日期、地区、曲数（有才写）。 */
function candidateName(candidate: MatchCandidateDTO): string {
  return [candidate.title === "" ? candidate.external_id.slice(0, 8) : candidate.title, candidate.artist, candidate.date, candidate.country, candidate.track_count > 0 ? `${formatCount(candidate.track_count)} 首` : ""]
    .filter((part) => part !== "")
    .join(" ");
}

type PickState = { pending: string | null; picked: string | null; failed: { externalId: string; corroboration: boolean } | null };

/** 候选表：组有几个版本时可以展开收起（含和本地曲数相同的版本的组默认展开）；悬停或聚焦一行时，曲数和本地不同就把本地的曲数标出来。 */
function CandidateTable({
  groups,
  local,
  pick,
  onPick,
  onHover,
}: {
  groups: readonly CandidateGroup[];
  local: Local;
  pick: PickState;
  onPick: (candidate: MatchCandidateDTO) => void;
  onHover: (differs: boolean) => void;
}) {
  // 用户点过的组：在默认（含本地曲数的组展开，其余收起）的基础上取反；本地曲数晚到时默认跟着变，不会停在加载前的状态。
  const [toggled, setToggled] = useState<ReadonlySet<string>>(() => new Set());
  const [showAll, setShowAll] = useState(false);
  const busy = pick.pending !== null || pick.picked !== null;
  const collapsed = pick.picked !== null && !showAll;
  const total = groups.reduce((sum, group) => sum + group.candidates.length, 0);
  const differs = (candidate: MatchCandidateDTO) => local.trackCount !== null && candidate.track_count !== local.trackCount;
  const hoverProps = (candidate: MatchCandidateDTO) => ({
    onMouseEnter: () => onHover(differs(candidate)),
    onMouseLeave: () => onHover(false),
    onFocus: () => onHover(differs(candidate)),
    onBlur: () => onHover(false),
  });

  const pickCell = (candidate: MatchCandidateDTO) => {
    const name = candidateName(candidate);
    if (pick.picked === candidate.external_id) {
      return (
        <span className={styles.picked} role="img" aria-label={`已选：${name}`}>
          <Check size={16} aria-hidden="true" />
        </span>
      );
    }
    if (pick.pending === candidate.external_id) {
      return (
        <span className={styles.pending} role="status">
          正在核对…
        </span>
      );
    }
    return <Button variant="icon" icon={<Check size={16} />} label={`选这一版：${name}`} tooltip="选这一版（会重新核对曲目结构再写入）" disabled={busy} onClick={() => onPick(candidate)} />;
  };

  const failureRow = (candidate: MatchCandidateDTO) =>
    pick.failed?.externalId === candidate.external_id && pick.failed.corroboration ? (
      <tr className={styles.errorRow}>
        <td colSpan={5} role="alert">
          {local.trackCount === null || candidate.track_count === local.trackCount
            ? "这一版的曲目结构和本地对不上，没有写入。"
            : `这一版有 ${formatCount(candidate.track_count)} 首，本地是 ${formatCount(local.trackCount)} 首，曲目结构对不上，没有写入。`}
        </td>
      </tr>
    ) : null;

  const candidateRow = (candidate: MatchCandidateDTO, title: string | null) => {
    if (collapsed && pick.picked !== candidate.external_id) return null;
    const titleDiffers = title !== null && !sameText(title, local.title);
    return (
      <Fragment key={candidate.external_id}>
        <tr className={styles.row} data-state={pick.picked === candidate.external_id ? "picked" : pick.failed?.externalId === candidate.external_id ? "failed" : undefined} {...hoverProps(candidate)}>
          <td className={styles.titleCell} data-sub={title === null ? "" : undefined}>
            {title === null ? (
              <span className={styles.muted}>{versionLabel(candidate)}</span>
            ) : (
              <>
                <span data-mismatch={titleDiffers ? "" : undefined}>{title === "" ? candidate.external_id.slice(0, 8) : title}</span>
                {candidate.artist === "" ? null : <span className={styles.muted}> · {candidate.artist}</span>}
              </>
            )}
          </td>
          <td className={styles.num}>{candidate.date === "" ? <span className={styles.muted}>—</span> : candidate.date}</td>
          <td>{candidate.country === "" ? <span className={styles.muted}>—</span> : candidate.country}</td>
          <td className={styles.count}>
            <span data-mismatch={differs(candidate) ? "" : undefined} data-match={local.trackCount !== null && !differs(candidate) ? "" : undefined}>
              {formatCount(candidate.track_count)}
            </span>
          </td>
          <td className={styles.action}>{pickCell(candidate)}</td>
        </tr>
        {failureRow(candidate)}
      </Fragment>
    );
  };

  return (
    <>
      <div className={styles.tableWrap}>
      <table className={styles.table}>
        <thead>
          <tr>
            <th scope="col">候选</th>
            <th scope="col">日期</th>
            <th scope="col">地区</th>
            <th scope="col" className={styles.count}>
              曲数
            </th>
            <th scope="col" className={styles.action}>
              <VisuallyHidden>选这一版</VisuallyHidden>
            </th>
          </tr>
        </thead>
        <tbody>
          {groups.map((group) => {
            if (group.candidates.length === 1) {
              const [only] = group.candidates;
              return only === undefined ? null : candidateRow(only, group.title);
            }
            const expanded = toggled.has(group.key) !== group.matches || (collapsed && group.candidates.some((candidate) => candidate.external_id === pick.picked));
            const containsPicked = group.candidates.some((candidate) => candidate.external_id === pick.picked);
            if (collapsed && !containsPicked) return null;
            const counts = distinct(group.candidates.map((candidate) => String(candidate.track_count)));
            const title = group.title === "" ? "（无标题）" : group.title;
            return (
              <Fragment key={group.key}>
                <tr className={styles.groupRow}>
                  <td className={styles.titleCell}>
                    <span className={styles.groupTitle}>
                      <Button
                        variant="icon"
                        icon={expanded ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
                        label={`${expanded ? "收起" : "展开"}《${title}》的 ${formatCount(group.candidates.length)} 个版本`}
                        aria-expanded={expanded}
                        disabled={collapsed}
                        onClick={() =>
                          setToggled((current) => {
                            const next = new Set(current);
                            if (next.has(group.key)) next.delete(group.key);
                            else next.add(group.key);
                            return next;
                          })
                        }
                      />
                      <span>
                        <span data-mismatch={sameText(group.title, local.title) ? undefined : ""}>{title}</span>
                        {group.artist === "" ? null : <span className={styles.muted}> · {group.artist}</span>}
                        <StatusTag>{formatCount(group.candidates.length)} 版</StatusTag>
                      </span>
                    </span>
                  </td>
                  <td className={`${styles.num} ${styles.muted}`}>{distinct(group.candidates.map((candidate) => candidate.date.slice(0, 4))).join("、")}</td>
                  <td className={styles.muted}>{distinct(group.candidates.map((candidate) => candidate.country)).join(" ")}</td>
                  <td className={styles.count}>
                    <span data-mismatch={group.matches ? undefined : ""} data-match={group.matches ? "" : undefined}>
                      {counts.join(" / ")}
                    </span>
                  </td>
                  <td className={styles.action} />
                </tr>
                {expanded ? group.candidates.map((candidate) => candidateRow(candidate, null)) : null}
              </Fragment>
            );
          })}
        </tbody>
      </table>
      </div>
      {collapsed ? (
        <button type="button" className={styles.showAll} onClick={() => setShowAll(true)}>
          <ChevronDown size={14} aria-hidden="true" />
          其余 {formatCount(total - 1)} 个候选已收起
        </button>
      ) : null}
    </>
  );
}

/** 重新查询（只走程序）：进行中图标转动；受理后说明已排上，结果由后台写回。 */
function useRecheck({ releaseId, checkedAt }: { releaseId: string; checkedAt: string | null }) {
  const recheck = useRecheckRelease(releaseId);
  return {
    button: (
      <span className={styles.recheck} data-spinning={recheck.isPending ? "" : undefined}>
        <Button
          variant="icon"
          icon={<RotateCcw size={16} />}
          label={recheck.isSuccess ? "已排上重新查询" : "重新查询"}
          tooltip={checkedAt === null ? "重新查询" : `重新查询（上次 ${formatDateTime(checkedAt)}）`}
          busy={recheck.isPending}
          disabled={recheck.isSuccess}
          onClick={() => recheck.mutate()}
        />
      </span>
    ),
    notice: recheck.isError ? (
      <FailureNotice error={recheck.error} context="write" />
    ) : recheck.isSuccess ? (
      <Notice tone="info">已排上重新查询，结果由后台写回。</Notice>
    ) : null,
  };
}

/**
 * 一张有冲突的专辑：左边本地卡片（封面、曲数、年份、介质、目录），右上是“打开这张专辑”和“重新查询”；下面是候选表，
 * 和本地对不上的值（曲数、标题）用金色虚线标出。选一版会重新核对曲目结构再写入：进行中那一行写“正在核对…”，
 * 通过后其余候选收起、提示里有“在操作记录里查看”与“下一项”；对不上时就在那一行下面说明，没有写入。
 * item 是列表里的这一项；不在当前页（例如直接打开的地址）时读这张专辑的识别结论。
 */
export function ConflictDetail({ releaseId, item, refresh, onNext }: { releaseId: string; item: ConflictItem | undefined; refresh: () => void; onNext: (() => void) | undefined }) {
  const release = useRelease(releaseId);
  const results = useReleaseMatchResults(releaseId);
  const select = useSelectMatchCandidate(releaseId, refresh);
  const [hot, setHot] = useState(false);
  const fallback: ReleaseMatchResultDTO | undefined = results.data?.results.find((result) => result.status === "conflict");
  const conflict = item ?? fallback;
  const recheck = useRecheck({ releaseId, checkedAt: conflict?.checked_at ?? null });

  const local: Local = {
    title: release.data?.title ?? item?.title ?? "",
    artist: release.data?.album_artist ?? release.data?.artist ?? item?.artist ?? "",
    trackCount: release.data?.track_count ?? null,
  };
  const failure = select.isError ? failureOf(select.error) : null;
  const corroboration = failure?.kind === "http" && failure.code === "insufficient_corroboration";
  const pick: PickState = {
    pending: select.isPending ? select.variables.externalId : null,
    picked: select.isSuccess ? select.variables.externalId : null,
    failed: select.isError ? { externalId: select.variables.externalId, corroboration } : null,
  };

  if (conflict === undefined) {
    if (results.isPending) return <Skeleton label="正在加载这张专辑的候选" lines={6} />;
    return <p className={styles.muted}>这张专辑已经没有冲突了，可能刚重新查询过或已经选定。</p>;
  }
  const snapshotId = conflict.snapshot_id;
  const title = local.title === "" ? "（无标题）" : local.title;
  const facts = [release.data?.year === null || release.data?.year === undefined ? "" : String(release.data.year), release.data?.media_type ?? "", release.data?.edition ?? ""].filter((part) => part !== "");
  const groups = groupCandidates(conflict.candidates, local.trackCount);
  const directory = item?.directory ?? "";
  const groupId = item?.group_id;

  return (
    <article className={styles.detail} aria-labelledby="conflict-title">
      <header className={styles.local}>
        <span className={styles.cover} aria-hidden="true">
          <Cover artwork={release.data?.artwork ?? item?.artwork ?? null} title={title} variant="card" />
        </span>
        <div className={styles.localText}>
          <p className={styles.localLabel}>
            <Folder size={13} aria-hidden="true" />
            本地
          </p>
          <h2 id="conflict-title" className={styles.title}>
            {title}
          </h2>
          {local.artist === "" ? null : <p className={styles.muted}>{local.artist}</p>}
          <p className={styles.facts}>
            {local.trackCount === null ? null : (
              <span className={styles.trackFact} data-hot={hot ? "" : undefined}>
                <b>{formatCount(local.trackCount)}</b> 首
              </span>
            )}
            {facts.map((fact) => (
              <span key={fact}>{fact}</span>
            ))}
            {directory === "" ? null : (
              <span className={styles.directory} title={directory}>
                {directory}
              </span>
            )}
          </p>
        </div>
        <div className={styles.headActions}>
          {groupId === undefined ? null : (
            <IconLink label="打开这张专辑" icon={<ExternalLink size={16} />} renderLink={(props) => <Link to="/albums/$groupId" params={{ groupId }} search={{ release: releaseId }} {...props} />} />
          )}
          {recheck.button}
        </div>
      </header>
      {recheck.notice}
      {pick.picked === null ? null : (
        <Notice
          tone="success"
          action={
            <span className={styles.noticeActions}>
              <Link to="/settings/operations" search={{ release: releaseId }}>
                在操作记录里查看
              </Link>
              {onNext === undefined ? null : <Button onClick={onNext}>下一项</Button>}
            </span>
          }
        >
          已选这一版，封面、歌词与信息会在后台补上。
        </Notice>
      )}
      {select.isError && !corroboration ? <FailureNotice error={select.error} context="write" messages={{ item_stale: "候选已经变了，页面刷新后请再看一下。" }} /> : null}
      {pick.picked === null ? (
        <p className={styles.why}>
          {item?.categories[0] === undefined ? null : (
            <StatusTag tone="accent" icon={<ConflictCategoryIcon category={item.categories[0]} size={12} />}>
              {conflictReasonText(conflict.reason, conflict.conflicts)}
            </StatusTag>
          )}
          <span className={styles.muted}>
            {sourceName(conflict.source)} 给了 {formatCount(conflict.candidates.length)} 个候选；金色虚线是和本地对不上的值。
          </span>
        </p>
      ) : null}
      {snapshotId === null ? (
        <p className={styles.muted}>候选已经过期，重新查询之后再选。</p>
      ) : (
        <CandidateTable
          groups={groups}
          local={local}
          pick={pick}
          onHover={setHot}
          onPick={(candidate) => select.mutate({ source: conflict.source, snapshotId, externalId: candidate.external_id })}
        />
      )}
      {pick.picked === null ? <p className={styles.muted}>不选就保持原样。</p> : null}
    </article>
  );
}
