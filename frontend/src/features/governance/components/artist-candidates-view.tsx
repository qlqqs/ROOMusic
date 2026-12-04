import { Link } from "@tanstack/react-router";
import { formatCount } from "../../../shared/lib/number";
import { Button, VisuallyHidden } from "../../../shared/ui";
import { artistMetaText, type ArtistSummaryDTO } from "../../catalog";
import type { ArtistCandidateDTO } from "../api/decoders";
import { Check, EyeOff, GitMerge, Link2, Undo2 } from "lucide-react";
import { ArtistFace } from "./artist-face";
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
    return [{ text: "“" }, ...quoted, { text: `”括号中写有“${inner}”，可能是别名，也可能是所属团体` }];
  }
  if (reason.alias_part === "outer") return [{ text: "“" }, { text: bracketed, hl: true }, { text: `”去掉括号后为“${other}”` }];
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
export const candidateKey = (candidate: ArtistCandidateDTO) => {
  const first = candidate.key_pairs[0];
  return `${candidate.left.id}:${candidate.right.id}:${first?.left_key_id ?? ""}:${first?.right_key_id ?? ""}`;
};

/** 在这里刚处理完的结果：忽略、合并、恢复，或别处处理掉了（other）。 */
export type Handled = "ignored" | "merged" | "restored" | "other";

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

export function CandidateItem({ candidate, status, busy, handled, onMerge, onIgnore, onRestore }: CandidateItemProps) {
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
          <span>已忽略，这两个名称不再提示</span>
          <Button busy={busy} onClick={onRestore} aria-label={`恢复提示：${label}`}>
            恢复提示
          </Button>
        </div>
      ) : handled === "merged" ? (
        <div className={styles.handled} role="status">
          <Check size={16} aria-hidden="true" />
          <span>已合并</span>
        </div>
      ) : handled === "restored" ? (
        <div className={styles.handled} role="status">
          <Check size={16} aria-hidden="true" />
          <span>已恢复提示，已移回待处理</span>
        </div>
      ) : handled === "other" ? (
        <div className={styles.handled} role="status">
          <Check size={16} aria-hidden="true" />
          <span>已处理</span>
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
                  <Button variant="icon" icon={<EyeOff size={16} />} label={`忽略${label}`} tooltip="忽略：这两个名称不再提示" busy={busy} onClick={onIgnore} />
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
