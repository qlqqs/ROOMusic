import type { ArtistBioDTO, ArtistImageDTO } from "../api/decoders";
import { sourcePartsOf } from "../../../shared/ui/media-text";
import { messagesFor } from "../../../shared/i18n";
import { artistMessages } from "../messages";

export type ArtistMediaSource = ArtistImageDTO["source"] | ArtistBioDTO["source"];

/** 印章与来源图标的提示：“图片来源：维基百科 · CC BY-SA 4.0”。 */
export function sourceSummaryOf(what: "image" | "bio", media: { source: ArtistMediaSource; license: string | null }): string {
  const m = messagesFor(artistMessages);
  const parts = sourcePartsOf(media);
  return what === "image" ? m.imageSource(parts) : m.bioSourceSummary(parts);
}
