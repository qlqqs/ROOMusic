import { Check } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { Button, FailureNotice } from "../../../shared/ui";
import type { MatchCandidateDTO } from "../api/decoders";
import { useSelectMatchCandidate } from "../hooks/use-match-decisions";
import styles from "./match-candidates.module.css";

/** 候选的一行说明：标题、艺人，再加日期、地区、曲数（有才写）。 */
function candidateFacts(candidate: MatchCandidateDTO): string {
  return [candidate.date, candidate.country, candidate.track_count > 0 ? `${formatCount(candidate.track_count)} 首` : ""].filter((part) => part !== "").join(" · ");
}

/**
 * 有冲突时几张都对得上的候选（ADR 0009 第 6.3 节）：每张一行，行尾“选这一版”。选中的直接写成对应；
 * 不选就保持原样。整理页的“有冲突的专辑”和专辑详情的“外部识别”共用。插件来源的候选只列出，不给选。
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
  const select = useSelectMatchCandidate(releaseId, refresh);
  if (snapshotId === null || candidates.length === 0) return null;
  const pending = select.isPending ? select.variables.externalId : null;
  // 网页上只能选 MusicBrainz 的候选；插件候选由管家查询、选定（ADR 0012 D12）。
  const selectable = source === "musicbrainz";
  return (
    <>
      <ul className={styles.list}>
        {candidates.map((candidate) => {
          const facts = candidateFacts(candidate);
          const name = candidate.title === "" ? candidate.external_id.slice(0, 8) : candidate.title;
          return (
            <li key={candidate.external_id} className={styles.row}>
              <span className={styles.body}>
                <span className={styles.title}>
                  {name}
                  {candidate.artist === "" ? null : <span className={styles.artist}> · {candidate.artist}</span>}
                </span>
                {facts === "" ? null : <span className={styles.facts}>{facts}</span>}
              </span>
              {selectable ? (
                <Button
                  variant="icon"
                  icon={<Check size={16} />}
                  label={`选择此发行：${name}`}
                  tooltip="选择此发行"
                  disabled={select.isPending || select.isSuccess}
                  onClick={() => select.mutate({ source, snapshotId, externalId: candidate.external_id })}
                />
              ) : null}
              {pending === candidate.external_id ? <span className={styles.pending}>正在保存…</span> : null}
            </li>
          );
        })}
      </ul>
      {select.isError ? (
        <FailureNotice
          error={select.error}
          context="write"
          messages={{ item_stale: "候选已更改，页面已刷新，请重新确认。" }}
        />
      ) : null}
    </>
  );
}
