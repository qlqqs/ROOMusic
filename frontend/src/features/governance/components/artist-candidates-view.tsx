import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useMemo, useRef, useState } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { useStickyItems } from "../../../shared/lib/use-sticky-items";
import { Button, FailureNotice, LinkSegments, Pagination, QueryContent, Skeleton, VisuallyHidden, type LinkSegment } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { artistMetaText, type ArtistSummaryDTO } from "../../catalog";
import { artistsKeys, fetchArtist } from "../../artists";
import type { ArtistCandidateDTO, ArtistCandidateKind, ArtistCandidatePageDTO } from "../api/decoders";
import type { ArtistCommand, ArtistCommandResult, ArtistCommands } from "../hooks/use-artist-commands";
import { useArtistCandidates } from "../hooks/use-artist-candidates";
import { ArtistCommandNotice } from "./artist-command-notice";
import { Check, Contact, EyeOff, Fingerprint, GitMerge, Link2, Type, Undo2 } from "lucide-react";
import { ArtistFace } from "./artist-face";
import { IdentitySection, SameExternalSection } from "./artist-candidate-sections";
import { MergeCandidateDialog } from "./merge-artist-dialog";
import { handoffPrompts, StewardHandoffButton } from "../../steward";
import styles from "./artist-candidates-view.module.css";

/** 理由里的一段文字；hl 为真的是要高亮的关键文字（括号里的名字、两种写法）。 */
type ReasonPart = { text: string; hl?: boolean };

/** 一条理由：说清楚看到了什么，不下“就是同一个人”的结论。不认识的 kind 返回空数组，不显示。 */
function reasonParts(reason: ArtistCandidateDTO["reasons"][number]): ReasonPart[] {
  if (reason.kind === "album_track_one_to_one" && reason.album_artist_name !== undefined && reason.track_artist_name !== undefined) {
    return [{ text: "同一张专辑的专辑艺人写“" }, { text: reason.album_artist_name, hl: true }, { text: "”，曲目艺人写“" }, { text: reason.track_artist_name, hl: true }, { text: "”" }];
  }
  if (reason.kind !== "bracket_alias" || reason.bracket_side === undefined) return [];
  // bracketed 是带括号的写法，other 是另一个名字（等于括号里面或外面的部分）。
  const [bracketed, other] = reason.bracket_side === "left" ? [reason.left_name, reason.right_name] : [reason.right_name, reason.left_name];
  const inner = reason.alias_part === "inner" ? other : bracketed.match(/[（(]([^()（）]+)[)）]$/u)?.[1];
  if (inner !== undefined) {
    const at = bracketed.lastIndexOf(inner);
    const quoted: ReasonPart[] = at < 0 ? [{ text: bracketed }] : [{ text: bracketed.slice(0, at) }, { text: inner, hl: true }, { text: bracketed.slice(at + inner.length) }];
    return [{ text: "“" }, ...quoted, { text: `”括号里写着“${inner}”，可能是别名，也可能是所属团体` }];
  }
  if (reason.alias_part === "outer") return [{ text: "“" }, { text: bracketed, hl: true }, { text: `”去掉括号就是“${other}”` }];
  return [];
}

const reasonKey = (parts: readonly ReasonPart[]) => parts.map((part) => part.text).join("");

function Reason({ parts }: { parts: readonly ReasonPart[] }) {
  return (
    <>
      {parts.map((part, index) =>
        part.hl ? (
          <mark key={index} className={styles.hl}>
            {part.text}
          </mark>
        ) : (
          <span key={index}>{part.text}</span>
        ),
      )}
    </>
  );
}

function ArtistLink({ artist, end = false }: { artist: ArtistSummaryDTO; end?: boolean }) {
  const meta = artistMetaText(artist);
  return (
    <span className={styles.artist} data-end={end ? "" : undefined}>
      <ArtistFace name={artist.name} image={artist.image} />
      <span className={styles.artistText}>
        <Link to="/artists/$artistId" params={{ artistId: artist.id }} className={styles.name}>
          {artist.name}
        </Link>
        {meta === "" ? null : <span className={styles.meta}>{meta}</span>}
      </span>
    </span>
  );
}

/** 待处理（默认）或已忽略；已忽略只在地址里写 status=ignored。 */
export type ArtistCandidateStatus = "pending" | "ignored";

/**
 * 条目的 key：同一对艺人超过 100 个名字对时会分成几条，只用两位艺人的 ID 会重复，所以带上第一个名字对。
 * 同时用来标出正在读版本号的那一条。
 */
const candidateKey = (candidate: ArtistCandidateDTO) => {
  const first = candidate.key_pairs[0];
  return `${candidate.left.id}:${candidate.right.id}:${first?.left_key_id ?? ""}:${first?.right_key_id ?? ""}`;
};

/** 在这里刚处理完的结果：忽略、合并、恢复，或别处处理掉了（other）。 */
type Handled = "ignored" | "merged" | "restored" | "other";

type CandidateItemProps = {
  candidate: ArtistCandidateDTO;
  status: ArtistCandidateStatus;
  busy: boolean;
  /** 在这里刚处理完（忽略、合并或恢复）：卡片留在原处，换成结果与反向操作。 */
  handled: Handled | null;
  onMerge: () => void;
  onIgnore: () => void;
  onRestore: () => void;
};

function CandidateItem({ candidate, status, busy, handled, onMerge, onIgnore, onRestore }: CandidateItemProps) {
  const label = `“${candidate.left.name}”和“${candidate.right.name}”`;
  const seen = new Set<string>();
  const reasons = candidate.reasons.map(reasonParts).filter((parts) => {
    const key = reasonKey(parts);
    if (parts.length === 0 || seen.has(key)) return false;
    seen.add(key);
    return true;
  });
  return (
    <li className={styles.item} data-handled={handled ?? undefined}>
      <p className={styles.pair}>
        <ArtistLink artist={candidate.left} />
        <span className={styles.link}>
          <Link2 size={18} aria-hidden="true" />
          <VisuallyHidden>和</VisuallyHidden>
        </span>
        <ArtistLink artist={candidate.right} end />
      </p>
      {handled === "ignored" ? (
        <div className={styles.handled} role="status">
          <EyeOff size={16} aria-hidden="true" />
          <span>已忽略，这两个名字不再提示。</span>
          <Button busy={busy} onClick={onRestore} aria-label={`恢复提示：${label}`}>
            恢复提示
          </Button>
        </div>
      ) : handled === "merged" ? (
        <div className={styles.handled} role="status">
          <Check size={16} aria-hidden="true" />
          <span>已合并。</span>
        </div>
      ) : handled === "restored" ? (
        <div className={styles.handled} role="status">
          <Check size={16} aria-hidden="true" />
          <span>已恢复提示，回到待处理。</span>
        </div>
      ) : handled === "other" ? (
        <div className={styles.handled} role="status">
          <Check size={16} aria-hidden="true" />
          <span>已处理。</span>
        </div>
      ) : (
        <>
          {reasons.length === 0 ? null : (
            <ul className={styles.reasons}>
              {reasons.map((parts) => (
                <li key={reasonKey(parts)}>
                  <Reason parts={parts} />
                </li>
              ))}
            </ul>
          )}
          <div className={styles.foot}>
            {candidate.evidence_count > reasons.length ? <span className={styles.meta}>共 {formatCount(candidate.evidence_count)} 处</span> : <span />}
            <div className={styles.actions}>
              {status === "ignored" ? (
                <Button variant="icon" icon={<Undo2 size={16} />} label={`恢复提示：${label}`} tooltip="恢复提示" busy={busy} onClick={onRestore} />
              ) : (
                <>
                  <Button variant="icon" icon={<EyeOff size={16} />} label={`忽略${label}`} tooltip="忽略：这两个名字不再提示" busy={busy} onClick={onIgnore} />
                  <Button icon={<GitMerge size={16} />} busy={busy} onClick={onMerge} aria-label={`合并${label}…`}>
                    合并…
                  </Button>
                </>
              )}
            </div>
          </div>
        </>
      )}
    </li>
  );
}

/** 待处理 / 已忽略的切换：分段链接，带各自的总数；链接不带页码，切换后回到第一页。 */
function CandidateStatusFilter({ status, counts }: { status: ArtistCandidateStatus; counts: Record<ArtistCandidateStatus, number | undefined> }) {
  const items: LinkSegment[] = (["pending", "ignored"] as const).map((target) => {
    const label = target === "ignored" ? "已忽略" : "待处理";
    const count = counts[target] === undefined ? null : formatCount(counts[target]);
    return { key: target, label, count, current: status === target, accessibleName: count === null ? label : `${label}，${count} 条` };
  });
  return (
    <LinkSegments
      label="候选状态"
      variant="segments"
      items={items}
      renderLink={(item, props) => <Link to="/artist-candidates" search={{ status: item.key === "ignored" ? "ignored" : undefined }} activeOptions={{ explicitUndefined: true }} {...props} />}
    />
  );
}

const kindTabs: readonly { key: ArtistCandidateKind; label: string; icon: React.ReactNode; prompt: string }[] = [
  { key: "name", label: "名字相近", icon: <Type size={15} />, prompt: handoffPrompts.artistCandidates },
  { key: "same_external", label: "同一外部艺人", icon: <Fingerprint size={15} />, prompt: "处理重复艺人页“同一外部艺人”的候选" },
  { key: "identity", label: "身份建议", icon: <Contact size={15} />, prompt: "处理重复艺人页的身份建议" },
];

/** 三类候选的标签栏：数目取接口的 summary（待处理数，不随分页变化）；名字相近不写进地址。 */
function KindTabs({ kind, summary }: { kind: ArtistCandidateKind; summary: ArtistCandidatePageDTO["summary"] | undefined }) {
  const items: LinkSegment[] = kindTabs.map((tab) => {
    const count = summary === undefined ? null : formatCount(summary[tab.key]);
    return { key: tab.key, label: tab.label, icon: tab.icon, count, current: kind === tab.key, accessibleName: count === null ? tab.label : `${tab.label}，${count} 条` };
  });
  return (
    <LinkSegments
      label="候选类别"
      variant="tabs"
      items={items}
      renderLink={(item, props) => (
        <Link to="/artist-candidates" search={{ kind: item.key === "name" ? undefined : (item.key as "same_external" | "identity") }} activeOptions={{ explicitUndefined: true }} {...props} />
      )}
    />
  );
}

const isNameCandidate = (item: ArtistCandidatePageDTO["items"][number]): item is ArtistCandidateDTO => item.kind === undefined || item.kind === "name";

function handledIn(entry: { scope: string; kind: Handled } | undefined, scope: string): Handled | null {
  return entry !== undefined && entry.scope === scope ? entry.kind : null;
}

/**
 * “重复艺人”（管理员）：三类候选各一个标签，名字相近（默认）、同一外部艺人、身份建议；每类有自己的列表与动作。
 */
export function ArtistCandidatesView({ page, status, kind, commands }: { page: number; status: ArtistCandidateStatus; kind: ArtistCandidateKind; commands: ArtistCommands }) {
  // 标签上的数目：三类都在 summary 里，读当前这一类的第一页即可（与列表共用缓存）。
  const summary = useArtistCandidates(1, false, kind).data?.summary;
  const tab = kindTabs.find((item) => item.key === kind) ?? kindTabs[0];
  return (
    <>
      <div className={styles.tabs}>
        <KindTabs kind={kind} summary={summary} />
        {kind === "name" || tab === undefined ? null : <StewardHandoffButton prompt={tab.prompt} count={summary?.[kind]} />}
      </div>
      {kind === "same_external" ? <SameExternalSection page={page} commands={commands} /> : kind === "identity" ? <IdentitySection page={page} /> : <NameCandidatesView page={page} status={status} commands={commands} />}
    </>
  );
}

/**
 * “重复艺人 › 名字相近”（管理员）：只是提示，理由来自明确的标签信号。可以合并（选留下哪一位）或忽略；忽略后同一对名字不再提示，
 * 结果提示里可以马上恢复，之后也能在“已忽略”里逐条恢复（已忽略的不提供合并，先恢复再到待处理里操作）。
 * 合并、忽略、恢复都要两边的版本号，在点下去时读两位艺人的详情。状态与页码在地址里，越界时改到末页。
 */
function NameCandidatesView({ page, status, commands }: { page: number; status: ArtistCandidateStatus; commands: ArtistCommands }) {
  const ignoredView = status === "ignored";
  const statusSearch = ignoredView ? ("ignored" as const) : undefined;
  const candidates = useArtistCandidates(page, ignoredView);
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  const navigate = useNavigate();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const [merging, setMerging] = useState<ArtistCandidateDTO | null>(null);
  const [loading, setLoading] = useState<string | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  // 在这里刚处理完的候选：卡片留在原处，换成结果与反向操作（见 CandidateItem）。
  // 结果只属于发起操作的状态与页码，切到别的分段或页码后卡片按那边的列表显示；同一对候选只记最近一次结果，
  // 已忽略里恢复后回到待处理，不会再显示之前在待处理里的“已忽略”。
  const scope = `${status}|${page}`;
  const [handled, setHandled] = useState<ReadonlyMap<string, { scope: string; kind: Handled }>>(new Map());
  const mark = (at: string, key: string, kind: Handled | null) =>
    setHandled((current) => {
      const next = new Map(current);
      if (kind === null) next.delete(key);
      else next.set(key, { scope: at, kind });
      return next;
    });
  // 最近一次忽略或恢复的回调：“结果未确认”后重试成功时照样把结果写进卡片。
  const [lastIgnore, setLastIgnore] = useState<(() => void) | null>(null);
  const other = useArtistCandidates(1, !ignoredView);
  const nameItems = useMemo(() => candidates.data?.items.filter(isNameCandidate), [candidates.data]);
  const entries = useStickyItems(nameItems, candidateKey, scope, candidates.isPlaceholderData);
  const pagination = candidates.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !candidates.isPlaceholderData,
    onOutOfRange: (lastPage) => void navigate({ to: "/artist-candidates", search: { status: statusSearch, page: lastPage > 1 ? lastPage : undefined }, replace: true }),
  });

  // 忽略与恢复需要两边现在的版本号：读两位艺人的详情（不沿用旧缓存），再提交。
  const revisionOf = async (artistId: string) => {
    const response = await queryClient.fetchQuery({ queryKey: [...artistsKeys.all(generation), "revision", artistId], queryFn: ({ signal }) => fetchArtist(artistId, signal), staleTime: 0, gcTime: 0 });
    return response.data.revision;
  };
  const ignore = async (candidate: ArtistCandidateDTO, ignored: boolean) => {
    setLoading(candidateKey(candidate));
    setLoadError(null);
    commands.dismiss();
    try {
      const [revision, otherRevision] = await Promise.all([revisionOf(candidate.left.id), revisionOf(candidate.right.id)]);
      const key = candidateKey(candidate);
      const at = scope;
      const done = () => mark(at, key, ignored ? "ignored" : ignoredView ? "restored" : null);
      setLastIgnore(() => done);
      commands.submit(
        {
          kind: "ignore",
          artist: { id: candidate.left.id, name: candidate.left.name },
          revision,
          other: { id: candidate.right.id, name: candidate.right.name },
          otherRevision,
          keyPairs: candidate.key_pairs,
          ignored,
        },
        // 待处理里忽略：卡片换成“已忽略”；随后在卡片里恢复，卡片回到原样。已忽略里恢复：卡片换成“已恢复”。
        { onSucceeded: done },
      );
    } catch (error) {
      setLoadError(error);
    } finally {
      setLoading(null);
    }
  };
  // 刚忽略的提示马上恢复：版本号用这次结果里的。
  const unignore = (command: ArtistCommand, result: ArtistCommandResult) => {
    if (command.kind !== "ignore" || result.kind !== "ignore") return;
    commands.submit({ ...command, revision: result.result.revision, otherRevision: result.result.other_revision, ignored: false });
  };

  if (candidates.isError && candidates.data === undefined && isHttpFailure(failureOf(candidates.error), 503, "artist_catalog_preparing")) {
    return <p role="status">艺人信息正在整理，请稍后再试。</p>;
  }
  const pendingIgnore = commands.state.status === "pending" && commands.state.command.kind === "ignore" ? commands.state.command : null;
  // 忽略与恢复的结果写在卡片里，不在上方再提示一遍；合并与失败仍在上方。
  const ignoreDone = commands.state.status === "succeeded" && commands.state.command.kind === "ignore";
  const counts = {
    pending: ignoredView ? other.data?.pagination.total : pagination?.total,
    ignored: ignoredView ? pagination?.total : other.data?.pagination.total,
  };
  return (
    <>
      <div className={styles.toolbar}>
        <CandidateStatusFilter status={status} counts={counts} />
        <StewardHandoffButton prompt={handoffPrompts.artistCandidates} count={counts.pending} />
      </div>
      {ignoreDone ? null : (
        <ArtistCommandNotice
          state={commands.state}
          artistId={null}
          hideFailure={merging !== null}
          onUnignore={unignore}
          onRetry={() => commands.retry(commands.state.status === "failed" && commands.state.command.kind === "ignore" && lastIgnore !== null ? { onSucceeded: lastIgnore } : undefined)}
        />
      )}
      {loadError === null ? null : <FailureNotice error={loadError} action={<Button onClick={() => setLoadError(null)}>关闭</Button>} />}
      <section aria-labelledby="artist-candidates-title" className={styles.section}>
        <VisuallyHidden>
          <h2 id="artist-candidates-title" ref={headingRef} tabIndex={-1}>
            {ignoredView ? "已忽略的候选" : "候选"}
          </h2>
        </VisuallyHidden>
        <QueryContent query={candidates} loading={<Skeleton label="正在加载候选" lines={4} />}>
          {(data) =>
            outOfRange ? (
              <Skeleton label="正在加载候选" lines={4} />
            ) : data.pagination.total === 0 && entries.length === 0 ? (
              <p className={styles.empty}>{ignoredView ? "没有忽略过的候选。" : "现在没有需要确认的候选。"}</p>
            ) : (
              <div className={styles.results} aria-busy={candidates.isPlaceholderData}>
                <ul className={styles.list}>
                  {entries.map(({ item: candidate, done }) => {
                    const key = candidateKey(candidate);
                    const busy = loading === key || (pendingIgnore !== null && pendingIgnore.artist.id === candidate.left.id && pendingIgnore.other.id === candidate.right.id);
                    return (
                      <CandidateItem
                        key={key}
                        candidate={candidate}
                        status={status}
                        busy={busy}
                        handled={handledIn(handled.get(key), scope) ?? (done ? "other" : null)}
                        onMerge={() => {
                          commands.dismiss();
                          setMerging(candidate);
                        }}
                        onIgnore={() => void ignore(candidate, true)}
                        onRestore={() => void ignore(candidate, false)}
                      />
                    );
                  })}
                </ul>
                <Pagination
                  label="候选分页"
                  page={data.pagination.page}
                  pageCount={pageCountOf(data.pagination.total, data.pagination.page_size)}
                  renderLink={(target, props) => (
                    <Link
                      to="/artist-candidates"
                      search={{ status: statusSearch, page: target > 1 ? target : undefined }}
                      onClick={() => {
                        headingRef.current?.scrollIntoView({ block: "start" });
                        headingRef.current?.focus({ preventScroll: true });
                      }}
                      {...props}
                    />
                  )}
                />
              </div>
            )
          }
        </QueryContent>
      </section>
      <MergeCandidateDialog pair={merging} commands={commands} onClose={() => setMerging(null)} onMerged={() => merging !== null && mark(scope, candidateKey(merging), "merged")} />
    </>
  );
}
