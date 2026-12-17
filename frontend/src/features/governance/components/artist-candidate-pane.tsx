import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { Button, FailureNotice, useMutationToast } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { artistsKeys, fetchArtist } from "../../artists";
import type { ArtistSummaryDTO } from "../../catalog";
import type { ArtistCandidateDTO, IdentityCandidateDTO, SameExternalCandidateDTO } from "../api/decoders";
import { decideIdentitySuggestion, decideVerification, revertOperation } from "../api/endpoints";
import type { ArtistCommands } from "../hooks/use-artist-commands";
import { governanceKeys } from "../query-keys";
import { type SameExternalHandled, SameExternalItem, type Verdict, VerifyIdentityItem, WebIdentityItem } from "./artist-candidate-sections";
import { CandidateItem, type Handled } from "./artist-candidates-view";
import { governanceFailureMessages } from "./governance-messages";
import { MergeCandidateDialog } from "./merge-artist-dialog";
import { UndoOperationButton } from "./undo-operation-button";
import styles from "./artist-candidates-view.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

export type ArtistCandidateRowDTO = ArtistCandidateDTO | SameExternalCandidateDTO | IdentityCandidateDTO;

type PaneProps = { commands: ArtistCommands };

/** 忽略与恢复要两位艺人现在的版本号：读详情（不沿用旧缓存）。 */
function useRevisionOf() {
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  return async (artistId: string) => {
    const response = await queryClient.fetchQuery({ queryKey: [...artistsKeys.all(generation), "revision", artistId], queryFn: ({ signal }) => fetchArtist(artistId, signal), staleTime: 0, gcTime: 0 });
    return response.data.revision;
  };
}

function NamePane({ candidate, ignored, commands }: PaneProps & { candidate: ArtistCandidateDTO; ignored: boolean }) {
  const m = useMessages(governanceMessages);
  const revisionOf = useRevisionOf();
  const [handled, setHandled] = useState<Handled | null>(null);
  const [merging, setMerging] = useState(false);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);
  const ignore = async (value: boolean) => {
    setLoading(true);
    setLoadError(null);
    commands.dismiss();
    try {
      const [revision, otherRevision] = await Promise.all([revisionOf(candidate.left.id), revisionOf(candidate.right.id)]);
      commands.submit(
        { kind: "ignore", artist: { id: candidate.left.id, name: candidate.left.name }, revision, other: { id: candidate.right.id, name: candidate.right.name }, otherRevision, keyPairs: candidate.key_pairs, ignored: value },
        { onSucceeded: () => setHandled(value ? "ignored" : ignored ? "restored" : null) },
      );
    } catch (error) {
      setLoadError(error);
    } finally {
      setLoading(false);
    }
  };
  const pending = commands.state.status === "pending" && commands.state.command.kind === "ignore" && commands.state.command.artist.id === candidate.left.id;
  return (
    <>
      {loadError === null ? null : <FailureNotice error={loadError} action={<Button onClick={() => setLoadError(null)}>{m.close}</Button>} />}
      <ul className={styles.list} data-single="">
        <CandidateItem
          candidate={candidate}
          status={ignored ? "ignored" : "pending"}
          busy={loading || pending}
          handled={handled}
          onMerge={() => {
            commands.dismiss();
            setMerging(true);
          }}
          onIgnore={() => void ignore(true)}
          onRestore={() => void ignore(false)}
        />
      </ul>
      <MergeCandidateDialog pair={merging ? candidate : null} commands={commands} onClose={() => setMerging(false)} onMerged={() => setHandled("merged")} />
    </>
  );
}

function SameExternalPane({ item, commands }: PaneProps & { item: SameExternalCandidateDTO }) {
  const m = useMessages(governanceMessages);
  const revisionOf = useRevisionOf();
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const [handled, setHandled] = useState<SameExternalHandled | null>(null);
  const [merging, setMerging] = useState(false);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);
  const restore = useMutation({
    mutationFn: (operationId: string) => revertOperation(operationId, newIdempotencyKey()),
    onSuccess: () => {
      setHandled({ kind: "restored" });
      if (scope.isCurrent()) void queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) });
      void commands.refresh();
    },
  });
  const [left, right] = item.same_external.artists;
  const ignore = async () => {
    if (left === undefined || right === undefined) return;
    setLoading(true);
    setLoadError(null);
    commands.dismiss();
    try {
      const [revision, otherRevision] = await Promise.all([revisionOf(left.id), revisionOf(right.id)]);
      commands.submit(
        { kind: "ignore", artist: { id: left.id, name: left.name }, revision, other: { id: right.id, name: right.name }, otherRevision, keyPairs: [], ignored: true, externalId: item.same_external.external_id },
        { onSucceeded: (result) => result.kind === "ignore" && setHandled({ kind: "ignored", operationId: result.result.operation_id }) },
      );
    } catch (error) {
      setLoadError(error);
    } finally {
      setLoading(false);
    }
  };
  return (
    <>
      {loadError === null ? null : <FailureNotice error={loadError} action={<Button onClick={() => setLoadError(null)}>{m.close}</Button>} />}
      {restore.isError ? <FailureNotice error={restore.error} action={<Button onClick={() => restore.reset()}>{m.close}</Button>} /> : null}
      <ul className={styles.list} data-single="">
        <SameExternalItem
          item={item}
          busy={loading || restore.isPending}
          handled={handled}
          onMerge={() => {
            commands.dismiss();
            setMerging(true);
          }}
          onIgnore={() => void ignore()}
          onRestore={(operationId) => restore.mutate(operationId)}
        />
      </ul>
      <MergeCandidateDialog
        pair={merging && left !== undefined && right !== undefined ? { left: left as ArtistSummaryDTO, right: right as ArtistSummaryDTO } : null}
        commands={commands}
        onClose={() => setMerging(false)}
        onMerged={() => setHandled({ kind: "merged" })}
      />
    </>
  );
}

function IdentityPane({ item, commands }: PaneProps & { item: IdentityCandidateDTO }) {
  const m = useMessages(governanceMessages);
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const keys = useRef(new Map<string, string>());
  const keyFor = (id: string) => {
    const key = keys.current.get(id) ?? newIdempotencyKey();
    keys.current.set(id, key);
    return key;
  };
  const invalidate = () => {
    if (scope.isCurrent()) void queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) });
    void commands.refresh();
  };
  const decide = useMutation({
    mutationFn: ({ exceptionId, decision }: { exceptionId: string; decision: "accept" | "decline" }) => decideIdentitySuggestion(exceptionId, decision, keyFor(`${exceptionId}/${decision}`)),
    onSuccess: invalidate,
  });
  const verify = useMutation({
    mutationFn: ({ itemId, verdict }: { itemId: string; verdict: Verdict }) =>
      decideVerification(itemId, verdict, verdict === "same" ? m.apSameReason : m.apDifferentReason, keyFor(`${itemId}/${verdict}`)),
    onSuccess: invalidate,
  });
  useMutationToast(decide, { success: () => ({ tone: "success", message: decide.variables?.decision === "accept" ? m.apAccepted : m.apDeclined }) });
  // 撤销之后再判定是一次新操作：换新的幂等键，判定按钮回来。
  const undone = () => {
    keys.current.clear();
    verify.reset();
  };
  useMutationToast(verify, {
    success: ({ data }) => {
      const messages = { same: m.apSame, different: m.apDifferent, kept: m.apKept, already_linked: m.apAlreadyLinked, stale: m.apStale };
      return {
        tone: "success",
        message: messages[data.resolution],
        action: data.operation_id === undefined || data.resolution === "already_linked" || data.resolution === "stale" ? null : <UndoOperationButton operationId={data.operation_id} onUndone={undone} />,
      };
    },
    failure: { title: m.apSaveFailed, messages: governanceFailureMessages },
  });
  if (verify.isSuccess && (verify.data.data.resolution === "already_linked" || verify.data.data.resolution === "stale")) return null;
  const identity = item.identity;
  return (
    <>
      {decide.isError ? <FailureNotice error={decide.error} action={<Button onClick={() => decide.reset()}>{m.close}</Button>} /> : null}
      <ul className={styles.list} data-single="">
        {identity.kind === "resolve_artist_identity" ? (
          <WebIdentityItem
            identity={identity}
            busy={decide.isPending}
            decided={decide.isSuccess ? decide.variables.decision : null}
            onDecide={(decision) => decide.mutate({ exceptionId: identity.exception_id, decision })}
          />
        ) : (
          <VerifyIdentityItem
            identity={identity}
            busy={verify.isPending}
            decided={verify.isSuccess ? verify.variables.verdict : null}
            onDecide={(verdict) => verify.mutate({ itemId: identity.pending_item_id, verdict })}
          />
        )}
      </ul>
    </>
  );
}

/**
 * 待处理页的艺人候选详情：名称相近（合并、忽略、恢复提示）、同一外部艺人（合并、忽略、撤销忽略）、身份建议（采纳或拒绝；署名与合并核对判断是不是同一位）。
 * ignored 为真时是已处理里已忽略的名称候选，只有“恢复提示”。处理结果留在卡片里。
 */
export function ArtistCandidatePane({ candidate, ignored, commands }: { candidate: ArtistCandidateRowDTO; ignored: boolean; commands: ArtistCommands }) {
  if (candidate.kind === "same_external") return <SameExternalPane item={candidate} commands={commands} />;
  if (candidate.kind === "identity") return <IdentityPane item={candidate} commands={commands} />;
  return <NamePane candidate={candidate} ignored={ignored} commands={commands} />;
}
