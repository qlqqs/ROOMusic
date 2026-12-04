import { ArtistCandidatePane, type ArtistCandidateRowDTO, type ArtistCommands } from "../../governance";
import type { ArtistInboxItemDTO } from "../api/decoders";

/** 列表行的标题、副标题与头像用的名字：名称相近与同一外部艺人是两位，身份建议是一位（核对可能涉及几位）。 */
export function artistTitleOf(candidate: ArtistCandidateRowDTO): { title: string; meta: string; names: string[] } {
  if (candidate.kind === "same_external") {
    const names = candidate.same_external.artists.map((artist) => artist.name);
    return { title: names.join(" · "), meta: "同一个外部艺人", names };
  }
  if (candidate.kind === "identity") {
    const identity = candidate.identity;
    if (identity.kind === "resolve_artist_identity") return { title: identity.artist.name, meta: "身份建议", names: [identity.artist.name] };
    const names = identity.artists.map((artist) => artist.name);
    return { title: names.join(" · "), meta: identity.kind === "verify_artist_credit" ? "署名核对" : "合并核对", names: names.length === 0 ? ["?"] : names };
  }
  return { title: `${candidate.left.name} · ${candidate.right.name}`, meta: "名称相近", names: [candidate.left.name, candidate.right.name] };
}

/** 待处理页的艺人候选详情：已处理里的是已忽略的名称候选。 */
export function ArtistPane({ item, view, commands }: { item: ArtistInboxItemDTO; view: "open" | "done"; commands: ArtistCommands }) {
  return <ArtistCandidatePane candidate={item.artist} ignored={view === "done"} commands={commands} />;
}
