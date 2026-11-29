import { Link } from "@tanstack/react-router";
import { Check, ChevronDown, ChevronRight, EyeOff, ExternalLink, Folder, Layers, RotateCcw, Undo2 } from "lucide-react";
import { Fragment, useState } from "react";
import { failureOf } from "../../../shared/api";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, FailureNotice, IconLink, Notice, Skeleton, StatusTag, TextArea, VisuallyHidden } from "../../../shared/ui";
import { Cover, useRelease } from "../../catalog";
import { sourceName } from "../../governance";
import type { ExternalMatchPreviewDTO, MatchCandidateDTO, ReleaseMatchResultDTO } from "../api/decoders";
import { conflictReasonText } from "../curation-text";
import { useRecheckRelease, useReleaseMatchResults } from "../hooks/use-curation";
import { useDismissConflict, useExternalMatch, useSelectMatchCandidate, useUndoDismissal } from "../hooks/use-match-decisions";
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
  locked,
  onPick,
  onMatchGroup,
  onHover,
}: {
  groups: readonly CandidateGroup[];
  local: Local;
  pick: PickState;
  /** 按组对应或确认不对应进行中、已完成时，不能再选。 */
  locked: boolean;
  onPick: (candidate: MatchCandidateDTO) => void;
  onMatchGroup: (group: CandidateGroup) => void;
  onHover: (differs: boolean) => void;
}) {
  // 用户点过的组：在默认（含本地曲数的组展开，其余收起）的基础上取反；本地曲数晚到时默认跟着变，不会停在加载前的状态。
  const [toggled, setToggled] = useState<ReadonlySet<string>>(() => new Set());
  const [showAll, setShowAll] = useState(false);
  const busy = pick.pending !== null || pick.picked !== null || locked;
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
              <VisuallyHidden>选这一版或按组对应</VisuallyHidden>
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
                  <td className={styles.action}>
                    <Button
                      variant="icon"
                      icon={<Layers size={16} />}
                      label={`按组对应：《${title}》`}
                      tooltip="分不出是哪一版时，只认到这张外部专辑（先预览）"
                      disabled={busy}
                      onClick={() => onMatchGroup(group)}
                    />
                  </td>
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

const levelText = (level: ExternalMatchPreviewDTO["level"]) => (level === "release_group" ? "只认到外部专辑（同组的几个版本分不出）" : "认到这一版");

/** 按组对应的预览：认到哪一层、外部专辑（不可信文本）与会改动的字段数；确认才写入。 */
function GroupMatchPreview({ preview, busy, onConfirm, onCancel }: { preview: ExternalMatchPreviewDTO; busy: boolean; onConfirm: () => void; onCancel: () => void }) {
  const edition = preview.edition;
  const facts = [edition.artist, edition.date, edition.country, edition.track_count === undefined ? "" : `${formatCount(edition.track_count)} 首`].filter((part) => part !== "");
  const changed = preview.changes?.length ?? 0;
  return (
    <section className={styles.panel} aria-labelledby="group-match-title">
      <h3 id="group-match-title" className={styles.panelTitle}>
        <Layers size={16} aria-hidden="true" /> 按组对应
      </h3>
      <p>
        《{edition.title === "" ? "（无标题）" : edition.title}》{facts.length === 0 ? null : <span className={styles.muted}> · {facts.join(" · ")}</span>}
      </p>
      <p className={styles.muted}>
        {levelText(preview.level)}；{changed === 0 ? "不改动字段。" : `会改动 ${formatCount(changed)} 个字段。`}可以在操作记录里撤销。
      </p>
      <div className={styles.panelActions}>
        <Button onClick={onCancel} disabled={busy}>
          取消
        </Button>
        <Button variant="primary" busy={busy} onClick={onConfirm}>
          {busy ? "正在写入…" : "确认按组对应"}
        </Button>
      </div>
    </section>
  );
}

/** 确认不对应：理由必填（写给以后的自己与管家看），本地文件变了才会重新识别。 */
function DismissForm({ busy, onConfirm, onCancel }: { busy: boolean; onConfirm: (reason: string) => void; onCancel: () => void }) {
  const [reason, setReason] = useState("");
  const [error, setError] = useState<string | null>(null);
  const submit = () => {
    const trimmed = reason.trim();
    if (trimmed === "") {
      setError("写一下为什么对不上。");
      return;
    }
    if ([...trimmed].length > 1000) {
      setError("理由最多 1000 字。");
      return;
    }
    onConfirm(trimmed);
  };
  return (
    <section className={styles.panel} aria-labelledby="dismiss-title">
      <h3 id="dismiss-title" className={styles.panelTitle}>
        <EyeOff size={16} aria-hidden="true" /> 确认不对应
      </h3>
      <TextArea
        label="不对应的理由"
        description="例如“本地是自制合集，外部没有这一版”。之后不再列为待处理，本地文件变了才会重新识别。"
        value={reason}
        error={error}
        rows={3}
        onChange={(event) => {
          setReason(event.target.value);
          setError(null);
        }}
      />
      <div className={styles.panelActions}>
        <Button onClick={onCancel} disabled={busy}>
          取消
        </Button>
        <Button variant="primary" busy={busy} onClick={submit}>
          {busy ? "正在保存…" : "确认不对应"}
        </Button>
      </div>
    </section>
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
 * 同组几个版本分不出时，组行上的“按组对应”先预览（认到哪一层、会改动几个字段）再确认，只认到外部专辑。
 * 哪一版都对不上时“确认不对应…”，写下理由后不再列为待处理，本地文件变了才重新识别；成功提示与已忽略的详情里都能撤销。
 * item 是列表里的这一项；不在当前页（例如直接打开的地址）时读这张专辑的识别结论。
 */
export function ConflictDetail({ releaseId, item, refresh, onNext }: { releaseId: string; item: ConflictItem | undefined; refresh: () => void; onNext: (() => void) | undefined }) {
  const release = useRelease(releaseId);
  const results = useReleaseMatchResults(releaseId);
  const select = useSelectMatchCandidate(releaseId, refresh);
  const external = useExternalMatch(releaseId, refresh);
  const dismiss = useDismissConflict(releaseId, refresh);
  const undo = useUndoDismissal(releaseId, refresh);
  const [hot, setHot] = useState(false);
  const [panel, setPanel] = useState<"group" | "dismiss" | null>(null);
  const [groupMbid, setGroupMbid] = useState<string | null>(null);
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
  // 列表项只在“已忽略”里带 dismissal；从专辑打开、或管家刚确认过不对应时，以这张专辑的匹配结果为准。
  const dismissal = item?.dismissal ?? results.data?.results.find((result) => result.source === conflict.source)?.dismissal ?? null;
  const settled = pick.picked !== null || external.apply.isSuccess || dismiss.isSuccess || undo.isSuccess;
  // 确认不对应生效时候选不能再选或按组对应（后端会拒绝）：先撤销。
  const locked = settled || external.apply.isPending || dismiss.isPending || panel !== null || (dismissal !== null && !undo.isSuccess);
  const matchGroup = (group: CandidateGroup) => {
    const [first] = group.candidates;
    if (first === undefined) return;
    setPanel("group");
    setGroupMbid(first.external_id);
    external.preview.reset();
    external.preview.mutate(first.external_id);
  };
  const closePanel = () => {
    setPanel(null);
    setGroupMbid(null);
    external.preview.reset();
  };
  const done = (text: string, operationId: string | null) => (
    <Notice
      tone="success"
      action={
        <span className={styles.noticeActions}>
          {operationId === null ? (
            <Link to="/settings/operations" search={{ release: releaseId }}>
              在操作记录里查看
            </Link>
          ) : (
            <Button icon={<Undo2 size={16} />} busy={undo.isPending} onClick={() => undo.mutate(operationId)}>
              撤销
            </Button>
          )}
          {onNext === undefined ? null : <Button onClick={onNext}>下一项</Button>}
        </span>
      }
    >
      {text}
    </Notice>
  );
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
      {external.apply.isSuccess ? done(external.apply.data.level === "release_group" ? "已按组对应：只认到外部专辑，信息会在后台补上。" : "已对应到这一版，封面、歌词与信息会在后台补上。", null) : null}
      {dismiss.isSuccess && !undo.isSuccess ? done("已确认不对应，不再列为待处理；本地文件变了才会重新识别。", dismiss.data.operation_id) : null}
      {undo.isSuccess ? <Notice tone="success">已撤销，这张专辑回到待处理。</Notice> : null}
      {undo.isError ? <FailureNotice error={undo.error} context="write" messages={{ revert_conflict: "之后又有了新的处理，不能直接撤销；请到操作记录里查看。" }} /> : null}
      {dismissal !== null && !undo.isSuccess && !dismiss.isSuccess ? (
        <Notice
          tone="info"
          title="已确认不对应"
          action={
            <Button icon={<Undo2 size={16} />} busy={undo.isPending} onClick={() => undo.mutate(dismissal.operation_id)}>
              撤销
            </Button>
          }
        >
          {dismissal.reason}（{formatDateTime(dismissal.created_at)}）
        </Notice>
      ) : null}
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
          locked={locked}
          onHover={setHot}
          onPick={(candidate) => select.mutate({ source: conflict.source, snapshotId, externalId: candidate.external_id })}
          onMatchGroup={matchGroup}
        />
      )}
      {panel === "group" && !external.apply.isSuccess ? (
        external.preview.isError ? (
          <FailureNotice error={external.preview.error} action={<Button onClick={closePanel}>关闭</Button>} />
        ) : external.preview.data === undefined ? (
          <Skeleton label="正在预览按组对应" lines={3} />
        ) : (
          <>
            {external.apply.isError ? <FailureNotice error={external.apply.error} context="write" messages={{ item_stale: "候选已经变了，页面刷新后请再看一下。" }} /> : null}
            <GroupMatchPreview preview={external.preview.data} busy={external.apply.isPending} onCancel={closePanel} onConfirm={() => groupMbid !== null && external.apply.mutate(groupMbid)} />
          </>
        )
      ) : null}
      {panel === "dismiss" && snapshotId !== null && !dismiss.isSuccess ? (
        <>
          {dismiss.isError ? <FailureNotice error={dismiss.error} context="write" messages={{ item_stale: "候选或本地文件已经变了，页面刷新后请再看一下。" }} /> : null}
          <DismissForm busy={dismiss.isPending} onCancel={() => setPanel(null)} onConfirm={(reason) => dismiss.mutate({ source: conflict.source, snapshotId, reason })} />
        </>
      ) : null}
      {!locked && dismissal === null && snapshotId !== null ? (
        <p className={styles.dismissRow}>
          <span className={styles.muted}>哪一版都对不上时：</span>
          <Button icon={<EyeOff size={16} />} onClick={() => setPanel("dismiss")}>
            确认不对应…
          </Button>
        </p>
      ) : null}
    </article>
  );
}
