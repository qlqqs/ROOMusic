import { ArtistCandidatePane, type ArtistCandidateRowDTO, type ArtistCommands } from "../../governance";
import type { ArtistInboxItemDTO } from "../api/decoders";
import { messagesFor } from "../../../shared/i18n";
import { inboxMessages } from "../messages";

/** 列表行的标题、副标题与头像用的名字：名称相近与同一外部艺人是两位，身份建议是一位（核对可能涉及几位）。 */
export function artistTitleOf(candidate: ArtistCandidateRowDTO): { title: string; meta: string; names: string[] } {
  const m = messagesFor(inboxMessages);
  if (candidate.kind === "same_external") {
    const names = candidate.same_external.artists.map((artist) => artist.name);
    return { title: names.join(" · "), meta: m.sameExternal, names };
  }
  if (candidate.kind === "identity") {
    const identity = candidate.identity;
    if (identity.kind === "resolve_artist_identity") return { title: identity.artist.name, meta: m.identitySuggestion, names: [identity.artist.name] };
    const names = identity.artists.map((artist) => artist.name);
    return { title: names.join(" · "), meta: identity.kind === "verify_artist_credit" ? m.creditCheck : m.mergeCheck, names: names.length === 0 ? ["?"] : names };
  }
  return { title: `${candidate.left.name} · ${candidate.right.name}`, meta: m.similarNames, names: [candidate.left.name, candidate.right.name] };
}

/** 待处理页的艺人候选详情：已处理里的是已忽略的名称候选。 */
export function ArtistPane({ item, view, commands }: { item: ArtistInboxItemDTO; view: "open" | "done"; commands: ArtistCommands }) {
  return <ArtistCandidatePane candidate={item.artist} ignored={view === "done"} commands={commands} />;
}
