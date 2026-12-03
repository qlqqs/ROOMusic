import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Check, CircleHelp, Disc3, EyeOff, GitMerge, Link2, X } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { useStickyItems } from "../../../shared/lib/use-sticky-items";
import { Button, FailureNotice, Pagination, QueryContent, Skeleton, useMutationToast, VisuallyHidden } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { artistsKeys, fetchArtist } from "../../artists";
import { artistMetaText, type ArtistSummaryDTO } from "../../catalog";
import type { IdentityCandidateDTO, SameExternalCandidateDTO, VerifyIdentityDTO, WebIdentityDTO } from "../api/decoders";
import { decideIdentitySuggestion, decideVerification, revertOperation } from "../api/endpoints";
import { sourceName } from "../change-summary";
import type { ArtistCommands } from "../hooks/use-artist-commands";
import { useArtistCandidates } from "../hooks/use-artist-candidates";
import { governanceKeys } from "../query-keys";
import { ArtistCommandNotice } from "./artist-command-notice";
import { ArtistFace } from "./artist-face";
import { governanceFailureMessages } from "./governance-messages";
import { MergeCandidateDialog } from "./merge-artist-dialog";
import { UndoOperationButton } from "./undo-operation-button";
import styles from "./artist-candidates-view.module.css";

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

/** 外部艺人页的地址：只认 MusicBrainz，其余来源只写编号。 */
function externalArtistHref(source: string, id: string): string | null {
  return source === "musicbrainz" ? `https://musicbrainz.org/artist/${encodeURIComponent(id)}` : null;
}

function ExternalId({ source, id }: { source: string; id: string }) {
  const href = externalArtistHref(source, id);
  const text = `${sourceName(source)} ${id.slice(0, 8)}`;
  return href === null ? (
    <span className={styles.meta}>{text}</span>
  ) : (
    <a href={href} target="_blank" rel="noreferrer noopener" className={styles.meta} title={id}>
      {text}
    </a>
  );
}

type SameExternalHandled = { kind: "ignored"; operationId: string } | { kind: "restored" } | { kind: "merged" } | { kind: "other" };

const sameExternalKey = (item: SameExternalCandidateDTO) => `${item.same_external.external_id}:${item.same_external.artists.map((artist) => artist.id).join(":")}`;

function SameExternalItem({
  item,
  busy,
  handled,
  onMerge,
  onIgnore,
  onRestore,
}: {
  item: SameExternalCandidateDTO;
  busy: boolean;
  handled: SameExternalHandled | null;
  onMerge: () => void;
  onIgnore: () => void;
  onRestore: (operationId: string) => void;
}) {
  const [left, right] = item.same_external.artists;
  if (left === undefined || right === undefined) return null;
  const label = `“${left.name}”和“${right.name}”`;
  const blocked = item.same_external.blocked;
  return (
    <li className={styles.item} data-handled={handled?.kind ?? undefined}>
      <p className={styles.pair}>
        <ArtistLink artist={left} />
        <span className={styles.link}>
          <Link2 size={18} aria-hidden="true" />
          <VisuallyHidden>和</VisuallyHidden>
        </span>
        <ArtistLink artist={right} end />
      </p>
      {handled?.kind === "ignored" ? (
        <div className={styles.handled} role="status">
          <EyeOff size={16} aria-hidden="true" />
          <span>已忽略，这两位艺人不再列出</span>
          <Button busy={busy} onClick={() => onRestore(handled.operationId)} aria-label={`撤销忽略：${label}`}>
            撤销
          </Button>
        </div>
      ) : handled !== null ? (
        <div className={styles.handled} role="status">
          <Check size={16} aria-hidden="true" />
          <span>{handled.kind === "merged" ? "已合并" : handled.kind === "restored" ? "已撤销忽略，已移回待处理" : "已处理"}</span>
        </div>
      ) : (
        <>
          <ul className={styles.reasons}>
            <li>
              两位艺人均匹配到 <ExternalId source="musicbrainz" id={item.same_external.external_id} /> 这位外部艺人
            </li>
            {blocked === null ? null : <li>没有自动合并：{blocked.message}</li>}
          </ul>
          <div className={styles.foot}>
            <span />
            <div className={styles.actions}>
              <Button variant="icon" icon={<EyeOff size={16} />} label={`忽略${label}`} tooltip="忽略：确实是两位不同的艺人" busy={busy} onClick={onIgnore} />
              <Button icon={<GitMerge size={16} />} busy={busy} onClick={onMerge} aria-label={`合并${label}…`}>
                合并…
              </Button>
            </div>
          </div>
        </>
      )}
    </li>
  );
}

function WebIdentityItem({ identity, busy, decided, onDecide }: { identity: WebIdentityDTO; busy: boolean; decided: "accept" | "decline" | null; onDecide: (decision: "accept" | "decline") => void }) {
  return (
    <li className={styles.item} data-handled={decided ?? undefined}>
      <p className={styles.pair}>
        <span className={styles.artist}>
          <ArtistFace name={identity.artist.name} image={null} />
          <span className={styles.artistText}>
            <Link to="/artists/$artistId" params={{ artistId: identity.artist.id }} className={styles.name}>
              {identity.artist.name}
            </Link>
            <span className={styles.meta}>网页查证的身份建议</span>
          </span>
        </span>
        <span className={styles.link}>
          <Link2 size={18} aria-hidden="true" />
          <VisuallyHidden>建议匹配</VisuallyHidden>
        </span>
        <span className={styles.artist} data-end="">
          <ExternalId source={identity.source} id={identity.external_id} />
        </span>
      </p>
      {decided !== null ? (
        <div className={styles.handled} role="status">
          <Check size={16} aria-hidden="true" />
          <span>{decided === "accept" ? "已采纳，此艺人已匹配到该外部身份" : "已拒绝此建议"}</span>
        </div>
      ) : (
        <>
          {identity.note === "" && identity.citations.length === 0 ? null : (
            <ul className={styles.reasons}>
              {identity.note === "" ? null : <li>{identity.note}</li>}
              {identity.citations.map((citation) => (
                <li key={citation.url}>
                  <a href={citation.url} target="_blank" rel="noreferrer noopener">
                    {citation.title === "" ? citation.url : citation.title}
                  </a>
                </li>
              ))}
            </ul>
          )}
          <div className={styles.foot}>
            <span />
            <div className={styles.actions}>
              <Button variant="icon" icon={<X size={16} />} label={`拒绝：${identity.artist.name} 的身份建议`} tooltip="拒绝此建议" busy={busy} onClick={() => onDecide("decline")} />
              <Button icon={<Check size={16} />} busy={busy} onClick={() => onDecide("accept")} aria-label={`采纳：${identity.artist.name} 的身份建议`}>
                采纳
              </Button>
            </div>
          </div>
        </>
      )}
    </li>
  );
}

type Verdict = "same" | "different";

// 署名位置的叫法与搜索里的一致；发行艺人与专辑艺人都叫“专辑艺人”。
const roleNames: Readonly<Record<string, string>> = {
  release_artist: "专辑艺人",
  album_artist: "专辑艺人",
  track_artist: "曲目艺人",
  lyricist: "作词",
  composer: "作曲",
  arranger: "编曲",
  conductor: "指挥",
  performer: "演奏",
  producer: "制作人",
};

/** 本地署名在哪里：“曲目艺人 · 曲名”，专辑一级只写角色。 */
function creditPlace(local: NonNullable<VerifyIdentityDTO["local"]>): string {
  const role = roleNames[local.role] ?? local.role;
  return local.track_title === undefined || local.track_title === "" ? role : `${role} · ${local.track_title}`;
}

const verdictDone: Readonly<Record<VerifyIdentityDTO["kind"], Record<Verdict, string>>> = {
  verify_artist_credit: { same: "已确认是同一位艺人，已关联到该外部艺人，署名不变", different: "已确认不是同一位艺人，不再提示" },
  verify_artist_merge: { same: "已合并这两位艺人", different: "已确认不是同一位艺人，不再提示" },
};

/**
 * 模型拿不准或搁置的身份核对：左边是本地署名，右边是外部艺人（署名核对）或另一位本地艺人（合并核对）。
 * “同一位”对署名只建立外部关联、不改署名，对合并是并成一位；“不是”记为不同，之后不再提出。都能从操作记录撤销。
 */
function VerifyIdentityItem({ identity, busy, decided, onDecide }: { identity: VerifyIdentityDTO; busy: boolean; decided: Verdict | null; onDecide: (verdict: Verdict) => void }) {
  const credit = identity.kind === "verify_artist_credit";
  const [first, second] = identity.artists;
  const localName = identity.local?.name ?? identity.before ?? first?.name ?? "";
  const otherName = credit ? (identity.external?.primary_name ?? "") : (identity.after ?? second?.name ?? "");
  const subject = `${localName} 与 ${otherName}`;
  return (
    <li className={styles.item} data-handled={decided ?? undefined}>
      <p className={styles.pair}>
        <span className={styles.artist}>
          <ArtistFace name={localName} image={null} />
          <span className={styles.artistText}>
            {first === undefined ? (
              <span className={styles.name}>{localName}</span>
            ) : (
              <Link to="/artists/$artistId" params={{ artistId: first.id }} className={styles.name}>
                {localName}
              </Link>
            )}
            <span className={styles.meta}>{identity.local === undefined ? "本地艺人" : creditPlace(identity.local)}</span>
          </span>
        </span>
        <span className={styles.link}>
          <CircleHelp size={18} aria-hidden="true" />
          <VisuallyHidden>{credit ? "是否同一位" : "是否合并"}</VisuallyHidden>
        </span>
        <span className={styles.artist} data-end="">
          {credit ? (
            <span className={styles.artistText}>
              <span className={styles.name}>{otherName}</span>
              {identity.external === undefined ? null : <ExternalId source={identity.external.provider} id={identity.external.artist_id} />}
            </span>
          ) : (
            <>
              <ArtistFace name={otherName} image={null} />
              <span className={styles.artistText}>
                {second === undefined ? (
                  <span className={styles.name}>{otherName}</span>
                ) : (
                  <Link to="/artists/$artistId" params={{ artistId: second.id }} className={styles.name}>
                    {otherName}
                  </Link>
                )}
                <span className={styles.meta}>本地艺人</span>
              </span>
            </>
          )}
        </span>
      </p>
      {decided !== null ? (
        <div className={styles.handled} role="status">
          <Check size={16} aria-hidden="true" />
          <span>{verdictDone[identity.kind][decided]}</span>
        </div>
      ) : (
        <>
          {identity.decision_reason === undefined || identity.decision_reason === "" ? null : (
            <ul className={styles.reasons}>
              <li>{identity.decision_reason}</li>
            </ul>
          )}
          <div className={styles.foot}>
            {identity.release === null ? (
              <span />
            ) : (
              <Link to="/albums/$groupId" params={{ groupId: identity.release.group_id }} search={{ release: identity.release.id }} className={styles.meta}>
                <Disc3 size={14} aria-hidden="true" /> 《{identity.release.title === "" ? "（无标题）" : identity.release.title}》
              </Link>
            )}
            <div className={styles.actions}>
              <Button variant="icon" icon={<X size={16} />} label={`不是同一位：${subject}`} tooltip="不是同一位" busy={busy} onClick={() => onDecide("different")} />
              <Button
                variant="icon"
                icon={credit ? <Link2 size={16} /> : <GitMerge size={16} />}
                label={credit ? `是同一位，关联外部艺人：${subject}` : `是同一位，合并：${subject}`}
                tooltip={credit ? "是同一位，关联外部艺人" : "是同一位，合并"}
                busy={busy}
                onClick={() => onDecide("same")}
              />
            </div>
          </div>
        </>
      )}
    </li>
  );
}

const identityKey = (item: IdentityCandidateDTO) => (item.identity.kind === "resolve_artist_identity" ? item.identity.exception_id : item.identity.pending_item_id);

/** 撤销一次操作（同一外部艺人的忽略）；成功后重读 governance 的查询。 */
function useRevertIgnore() {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  return useMutation({
    mutationFn: (operationId: string) => revertOperation(operationId, newIdempotencyKey()),
    onSuccess: () => {
      if (scope.isCurrent()) void queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) });
    },
  });
}

function SectionPagination({ page, total, pageSize, kind }: { page: number; total: number; pageSize: number; kind: "same_external" | "identity" }) {
  return (
    <Pagination
      label="候选分页"
      page={page}
      pageCount={pageCountOf(total, pageSize)}
      renderLink={(target, props) => <Link to="/artist-candidates" search={{ kind, page: target > 1 ? target : undefined }} {...props} />}
    />
  );
}

/**
 * “重复艺人 › 同一外部艺人”：两个本地艺人对应同一位 MusicBrainz 艺人、自动合并没有做的，写明为什么没合（后端的说明）。
 * 合并沿用名字候选的合并对话框；忽略带外部编号，撤销就是撤销那次忽略。
 */
export function SameExternalSection({ page, commands }: { page: number; commands: ArtistCommands }) {
  const candidates = useArtistCandidates(page, false, "same_external");
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  const navigate = useNavigate();
  const revert = useRevertIgnore();
  const [merging, setMerging] = useState<SameExternalCandidateDTO | null>(null);
  const [loading, setLoading] = useState<string | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [handled, setHandled] = useState<ReadonlyMap<string, SameExternalHandled>>(new Map());
  const mark = (key: string, value: SameExternalHandled) => setHandled((current) => new Map(current).set(key, value));
  const items = useMemo(() => candidates.data?.items.filter((item): item is SameExternalCandidateDTO => item.kind === "same_external"), [candidates.data]);
  const entries = useStickyItems(items, sameExternalKey, `same_external|${page}`, candidates.isPlaceholderData);
  const pagination = candidates.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !candidates.isPlaceholderData,
    onOutOfRange: (lastPage) => void navigate({ to: "/artist-candidates", search: { kind: "same_external", page: lastPage > 1 ? lastPage : undefined }, replace: true }),
  });
  const revisionOf = async (artistId: string) => {
    const response = await queryClient.fetchQuery({ queryKey: [...artistsKeys.all(generation), "revision", artistId], queryFn: ({ signal }) => fetchArtist(artistId, signal), staleTime: 0, gcTime: 0 });
    return response.data.revision;
  };
  const ignore = async (item: SameExternalCandidateDTO) => {
    const [left, right] = item.same_external.artists;
    if (left === undefined || right === undefined) return;
    const key = sameExternalKey(item);
    setLoading(key);
    setLoadError(null);
    commands.dismiss();
    try {
      const [revision, otherRevision] = await Promise.all([revisionOf(left.id), revisionOf(right.id)]);
      commands.submit(
        { kind: "ignore", artist: { id: left.id, name: left.name }, revision, other: { id: right.id, name: right.name }, otherRevision, keyPairs: [], ignored: true, externalId: item.same_external.external_id },
        { onSucceeded: (result) => result.kind === "ignore" && mark(key, { kind: "ignored", operationId: result.result.operation_id }) },
      );
    } catch (error) {
      setLoadError(error);
    } finally {
      setLoading(null);
    }
  };
  const ignoreDone = commands.state.status === "succeeded" && commands.state.command.kind === "ignore";
  const pendingIgnore = commands.state.status === "pending" && commands.state.command.kind === "ignore" ? commands.state.command : null;
  return (
    <>
      {ignoreDone ? null : <ArtistCommandNotice state={commands.state} artistId={null} hideFailure={merging !== null} onRetry={() => commands.retry()} />}
      {loadError === null ? null : <FailureNotice error={loadError} action={<Button onClick={() => setLoadError(null)}>关闭</Button>} />}
      {revert.isError ? <FailureNotice error={revert.error} action={<Button onClick={() => revert.reset()}>关闭</Button>} /> : null}
      <section aria-labelledby="same-external-title" className={styles.section}>
        <VisuallyHidden>
          <h2 id="same-external-title">同一外部艺人</h2>
        </VisuallyHidden>
        <QueryContent query={candidates} loading={<Skeleton label="正在加载候选…" lines={4} />}>
          {(data) =>
            outOfRange ? (
              <Skeleton label="正在加载候选…" lines={4} />
            ) : data.pagination.total === 0 && entries.length === 0 ? (
              <p className={styles.empty}>没有匹配到同一外部艺人的重复艺人。</p>
            ) : (
              <div className={styles.results} aria-busy={candidates.isPlaceholderData}>
                <ul className={styles.list}>
                  {entries.map(({ item, done }) => {
                    const key = sameExternalKey(item);
                    const [left] = item.same_external.artists;
                    const busy = loading === key || (revert.isPending && handled.get(key)?.kind === "ignored") || (pendingIgnore !== null && pendingIgnore.artist.id === left?.id);
                    return (
                      <SameExternalItem
                        key={key}
                        item={item}
                        busy={busy}
                        handled={handled.get(key) ?? (done ? { kind: "other" } : null)}
                        onMerge={() => {
                          commands.dismiss();
                          setMerging(item);
                        }}
                        onIgnore={() => void ignore(item)}
                        onRestore={(operationId) => revert.mutate(operationId, { onSuccess: () => mark(key, { kind: "restored" }) })}
                      />
                    );
                  })}
                </ul>
                <SectionPagination page={data.pagination.page} total={data.pagination.total} pageSize={data.pagination.page_size} kind="same_external" />
              </div>
            )
          }
        </QueryContent>
      </section>
      <MergeCandidateDialog
        pair={merging === null ? null : { left: merging.same_external.artists[0] as ArtistSummaryDTO, right: merging.same_external.artists[1] as ArtistSummaryDTO }}
        commands={commands}
        onClose={() => setMerging(null)}
        onMerged={() => merging !== null && mark(sameExternalKey(merging), { kind: "merged" })}
      />
    </>
  );
}

/**
 * “重复艺人 › 身份建议”：网页查证给出的外部身份（看过依据后采纳或拒绝），以及搁置的署名、合并核对（判断是不是同一位）。
 */
export function IdentitySection({ page }: { page: number }) {
  const candidates = useArtistCandidates(page, false, "identity");
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const navigate = useNavigate();
  const keys = useRef(new Map<string, string>());
  const [decided, setDecided] = useState<ReadonlyMap<string, "accept" | "decline">>(new Map());
  const decide = useMutation({
    mutationFn: ({ exceptionId, decision }: { exceptionId: string; decision: "accept" | "decline" }) => {
      const id = `${exceptionId}/${decision}`;
      const key = keys.current.get(id) ?? newIdempotencyKey();
      keys.current.set(id, key);
      return decideIdentitySuggestion(exceptionId, decision, key);
    },
    onSuccess: (_, { exceptionId, decision }) => {
      setDecided((current) => new Map(current).set(exceptionId, decision));
      if (scope.isCurrent()) void queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) });
    },
  });
  // 结论与下结论的时间：之后读回的列表里这一项又出现（撤销了），就回到可以判断的状态。
  const [verified, setVerified] = useState<ReadonlyMap<string, { verdict: Verdict; at: number }>>(new Map());
  const verify = useMutation({
    mutationFn: ({ itemId, verdict }: { itemId: string; verdict: Verdict }) => {
      const id = `${itemId}/${verdict}`;
      const key = keys.current.get(id) ?? newIdempotencyKey();
      keys.current.set(id, key);
      return decideVerification(itemId, verdict, verdict === "same" ? "管理员确认是同一位" : "管理员确认不是同一位", key);
    },
    onSuccess: (_, { itemId, verdict }) => {
      keys.current.delete(`${itemId}/same`);
      keys.current.delete(`${itemId}/different`);
      setVerified((current) => new Map(current).set(itemId, { verdict, at: Date.now() }));
      if (scope.isCurrent()) void queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) });
    },
  });
  useMutationToast(verify, {
    success: ({ data }) => ({ tone: "success", message: data.resolution === "same" ? "已确认是同一位艺人" : "已确认不是同一位艺人", action: <UndoOperationButton operationId={data.operation_id} /> }),
    failure: { title: "无法保存核对结果", messages: governanceFailureMessages },
  });
  const items = useMemo(() => candidates.data?.items.filter((item): item is IdentityCandidateDTO => item.kind === "identity"), [candidates.data]);
  const entries = useStickyItems(items, identityKey, `identity|${page}`, candidates.isPlaceholderData);
  const verdictOf = (itemId: string): Verdict | null => {
    const entry = verified.get(itemId);
    if (entry === undefined) return null;
    const listedAgain = !candidates.isPlaceholderData && candidates.dataUpdatedAt > entry.at && items?.some((item) => identityKey(item) === itemId) === true;
    return listedAgain ? null : entry.verdict;
  };
  const pagination = candidates.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !candidates.isPlaceholderData,
    onOutOfRange: (lastPage) => void navigate({ to: "/artist-candidates", search: { kind: "identity", page: lastPage > 1 ? lastPage : undefined }, replace: true }),
  });
  return (
    <>
      {decide.isError ? <FailureNotice error={decide.error} action={<Button onClick={() => decide.reset()}>关闭</Button>} /> : null}
      <section aria-labelledby="identity-title" className={styles.section}>
        <VisuallyHidden>
          <h2 id="identity-title">身份建议</h2>
        </VisuallyHidden>
        <QueryContent query={candidates} loading={<Skeleton label="正在加载身份建议…" lines={4} />}>
          {(data) =>
            outOfRange ? (
              <Skeleton label="正在加载身份建议…" lines={4} />
            ) : data.pagination.total === 0 && entries.length === 0 ? (
              <p className={styles.empty}>目前没有待处理的身份建议。</p>
            ) : (
              <div className={styles.results} aria-busy={candidates.isPlaceholderData}>
                <ul className={styles.list}>
                  {entries.map(({ item }) =>
                    item.identity.kind === "resolve_artist_identity" ? (
                      <WebIdentityItem
                        key={identityKey(item)}
                        identity={item.identity}
                        busy={decide.isPending && decide.variables.exceptionId === item.identity.exception_id}
                        decided={decided.get(item.identity.exception_id) ?? null}
                        onDecide={(decision) => item.identity.kind === "resolve_artist_identity" && decide.mutate({ exceptionId: item.identity.exception_id, decision })}
                      />
                    ) : (
                      <VerifyIdentityItem
                        key={identityKey(item)}
                        identity={item.identity}
                        busy={verify.isPending && verify.variables.itemId === item.identity.pending_item_id}
                        decided={verdictOf(item.identity.pending_item_id)}
                        onDecide={(verdict) => item.identity.kind !== "resolve_artist_identity" && verify.mutate({ itemId: item.identity.pending_item_id, verdict })}
                      />
                    ),
                  )}
                </ul>
                <SectionPagination page={data.pagination.page} total={data.pagination.total} pageSize={data.pagination.page_size} kind="identity" />
              </div>
            )
          }
        </QueryContent>
      </section>
    </>
  );
}

