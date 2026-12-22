import type { OperationChangesDTO, OperationItemDTO } from "../features/governance/api/decoders";
import { artistImage } from "./artist-media-data";

const artwork = {
  kind: "artist_external_artwork",
  source: "commons",
  external_id: "File:Portrait",
  artwork: { resource_id: artistImage.resource, mime: "image/png", width: 960, height: 640 },
} satisfies OperationChangesDTO;

const bio = {
  kind: "artist_external_bio",
  source: "wikipedia",
  external_id: "Test Artist",
  lang: "zh",
  length: 38,
} satisfies OperationChangesDTO;

const artistOperation = (changes: typeof artwork | typeof bio | ArtistEdit, number: number): OperationItemDTO => ({
  id: `00000000-0000-4000-8000-000000000${number}`,
  type: changes.kind,
  created_at: "2026-11-24T10:00:00Z",
  actor: { id: "00000000-0000-4000-8000-000000000002", username: "curator" },
  artist: { id: "00000000-0000-4000-8000-000000000001", name: "测试艺人", visible: true, redirect_artist_id: null },
  album: null,
  release: null,
  changes,
  origin: "source" in changes ? { source: "curation", provider_kind: "source", provider: changes.source } : null,
  reverts: null,
  reverted_by: null,
  revertible: true,
});

/** 自动补全的艺人图片与简介。 */
export const artistMediaOperations = [artwork, bio].map((changes, index) => artistOperation(changes, 100 + index));

type ArtistEdit = Extract<OperationChangesDTO, { kind: "artist_manual_image" | "artist_manual_bio" | "artist_link" }>;
const edits: readonly ArtistEdit[] = [
  { kind: "artist_manual_image", from: null, to: { resource_id: artistImage.resource, mime: "image/png", width: 960, height: 640 } },
  { kind: "artist_manual_bio", from: { lang: "zh", length: 38 }, to: { lang: "zh", length: 52 } },
  { kind: "artist_link", links: { musicbrainz: "00000000-0000-4000-8000-0000000000aa", wikidata: "Q42" }, removed_images: 1, removed_bios: 2 },
];

/** 管理员设定的艺人图片、简介与外部匹配。 */
export const artistEditOperations = edits.map((changes, index) => artistOperation(changes, 110 + index));
