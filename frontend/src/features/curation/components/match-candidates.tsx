import { Check } from "lucide-react";
import { regionName } from "../../catalog";
import { Button, FailureNotice, useMutationToast } from "../../../shared/ui";
import { UndoOperationButton } from "../../governance";
import type { MatchCandidateDTO } from "../api/decoders";
import { useSelectMatchCandidate } from "../hooks/use-match-decisions";
import { type FactTag, FactTags } from "./fact-tags";
import styles from "./match-candidates.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 候选的小标签：日期、地区、曲数（有才写），与已匹配发行的标签同一写法。 */
function candidateTags(candidate: MatchCandidateDTO): FactTag[] {
  const m = messagesFor(curationMessages);
  const tags: FactTag[] = [];
  if (candidate.date !== "") tags.push({ key: "date", text: candidate.date, tip: m.releaseDate });
  if (candidate.country !== "") tags.push({ key: "country", text: regionName(candidate.country), tip: m.region });
  if (candidate.track_count > 0) tags.push({ key: "count", text: m.trackCount(candidate.track_count) });
  return tags;
}

/**
 * 有冲突时对得上的候选（ADR 0009 第 6.3 节），列在外部识别冲突行的正文下面：每张一行，写法与已匹配的发行相同
 * （名称、艺人，下面一排小标签），行尾“选择此候选”。选中的直接写成对应；不选就保持原样。插件来源的候选只列出，不给选。
 */
export function MatchCandidates({
  releaseId,
  source,
  snapshotId,
  candidates,
  refresh,
}: {
  releaseId: string;
  source: string;
  snapshotId: string | null;
  candidates: readonly MatchCandidateDTO[];
  refresh: () => void;
}) {
  const m = useMessages(curationMessages);
  const select = useSelectMatchCandidate(releaseId, refresh);
  // 选定后这一行变成已匹配、候选收起；结果弹在顶部并带“撤销”。失败留在候选下面。
  useMutationToast(select, {
    success: (response) => {
      const operationId = response.data.selection?.operation_id;
      return { tone: "success", message: m.candidatePicked, ...(operationId === undefined ? {} : { action: <UndoOperationButton operationId={operationId} /> }) };
    },
    failure: false,
  });
  if (snapshotId === null || candidates.length === 0) return null;
  const pending = select.isPending ? select.variables.externalId : null;
  // 网页上只能选 MusicBrainz 的候选；插件候选由管家查询、选定（ADR 0012 D12）。
  const selectable = source === "musicbrainz";
  return (
    <>
      <ul className={styles.list} aria-label={m.candidates}>
        {candidates.map((candidate) => {
          const name = candidate.title === "" ? candidate.external_id.slice(0, 8) : candidate.title;
          return (
            <li key={candidate.external_id} className={styles.row}>
              <div className={styles.body}>
                <p className={styles.title}>
                  <span className={styles.name}>{name}</span>
                  {candidate.artist === "" ? null : <span className={styles.artist}>{candidate.artist}</span>}
                </p>
                <FactTags tags={candidateTags(candidate)} />
              </div>
              {pending === candidate.external_id ? <span className={styles.pending}>{m.saving}</span> : null}
              {selectable ? (
                <Button
                  variant="icon"
                  icon={<Check size={16} />}
                  label={m.pickCandidate(name)}
                  tooltip={m.pickCandidateShort}
                  disabled={select.isPending || select.isSuccess}
                  onClick={() => select.mutate({ source, snapshotId, externalId: candidate.external_id })}
                />
              ) : null}
            </li>
          );
        })}
      </ul>
      {select.isError ? (
        <FailureNotice
          error={select.error}
          context="write"
          messages={{ item_stale: m.candidateStale }}
        />
      ) : null}
    </>
  );
}
