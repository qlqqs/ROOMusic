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
import { SameExternalItem, VerifyIdentityItem, WebIdentityItem, type SameExternalHandled, type Verdict } from "./artist-candidate-sections";
import { CandidateItem, type Handled } from "./artist-candidates-view";
import { governanceFailureMessages } from "./governance-messages";
import { MergeCandidateDialog } from "./merge-artist-dialog";
import { UndoOperationButton } from "./undo-operation-button";
import styles from "./artist-candidates-view.module.css";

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
      {loadError === null ? null : <FailureNotice error={loadError} action={<Button onClick={() => setLoadError(null)}>关闭</Button>} />}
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
      {loadError === null ? null : <FailureNotice error={loadError} action={<Button onClick={() => setLoadError(null)}>关闭</Button>} />}
      {restore.isError ? <FailureNotice error={restore.error} action={<Button onClick={() => restore.reset()}>关闭</Button>} /> : null}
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
      decideVerification(itemId, verdict, verdict === "same" ? "管理员确认是同一位" : "管理员确认不是同一位", keyFor(`${itemId}/${verdict}`)),
    onSuccess: invalidate,
  });
  useMutationToast(decide, { success: () => ({ tone: "success", message: decide.variables?.decision === "accept" ? "已采纳这个外部身份" : "已拒绝这条建议" }) });
  // 撤销之后再判定是一次新操作：换新的幂等键，判定按钮回来。
  const undone = () => {
    keys.current.clear();
    verify.reset();
  };
  useMutationToast(verify, {
    success: ({ data }) => ({ tone: "success", message: data.resolution === "same" ? "已确认是同一位艺人" : "已确认不是同一位艺人", action: <UndoOperationButton operationId={data.operation_id} onUndone={undone} /> }),
    failure: { title: "无法保存核对结果", messages: governanceFailureMessages },
  });
  const identity = item.identity;
  return (
    <>
      {decide.isError ? <FailureNotice error={decide.error} action={<Button onClick={() => decide.reset()}>关闭</Button>} /> : null}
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
