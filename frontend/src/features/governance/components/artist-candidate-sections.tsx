import { Link } from "@tanstack/react-router";
import { Check, CircleHelp, Disc3, EyeOff, GitMerge, Link2, X } from "lucide-react";
import { Button, VisuallyHidden } from "../../../shared/ui";
import { artistMetaText, type ArtistSummaryDTO } from "../../catalog";
import type { SameExternalCandidateDTO, VerifyIdentityDTO, WebIdentityDTO } from "../api/decoders";
import { sourceName } from "../change-summary";
import { ArtistFace } from "./artist-face";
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

export type SameExternalHandled = { kind: "ignored"; operationId: string } | { kind: "restored" } | { kind: "merged" } | { kind: "other" };

export const sameExternalKey = (item: SameExternalCandidateDTO) => `${item.same_external.external_id}:${item.same_external.artists.map((artist) => artist.id).join(":")}`;

export function SameExternalItem({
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

export function WebIdentityItem({ identity, busy, decided, onDecide }: { identity: WebIdentityDTO; busy: boolean; decided: "accept" | "decline" | null; onDecide: (decision: "accept" | "decline") => void }) {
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

export type Verdict = "same" | "different";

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
export function VerifyIdentityItem({ identity, busy, decided, onDecide }: { identity: VerifyIdentityDTO; busy: boolean; decided: Verdict | null; onDecide: (verdict: Verdict) => void }) {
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
