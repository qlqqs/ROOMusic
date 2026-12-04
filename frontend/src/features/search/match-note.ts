import type { MatchField, MatchRole, SearchMatchDTO } from "./api/decoders";
import { messagesFor } from "../../shared/i18n";
import { searchMessages } from "./messages";

// “匹配到了什么”的小字：命中的不是这一行已经显示的文字时（例如作曲者、厂牌、编号），用一小段“字段：原文”说明，
// 不加别的解释，不做高亮（规范化会改变字数，按偏移高亮会错位）。
// 命中的是艺人本身（专辑艺人、曲目艺人、艺人名、别名）时不写：结果行已经写着艺人，再写一遍“专辑艺人：周杰伦”“别名：周杰伦”没有信息。

// 发行艺人与专辑艺人都叫“专辑艺人”（I6）。
function roleName(role: MatchRole, m: SearchText): string {
  switch (role) {
    case "release_artist":
    case "album_artist":
      return m.roleReleaseArtist;
    case "track_artist":
      return m.roleTrackArtist;
    case "lyricist":
      return m.roleLyricist;
    case "composer":
      return m.roleComposer;
    case "arranger":
      return m.roleArranger;
    case "conductor":
      return m.roleConductor;
    case "performer":
      return m.rolePerformer;
    case "producer":
      return m.roleProducer;
  }
}

function fieldName(field: MatchField, m: SearchText): string {
  switch (field) {
    case "release_title":
      return m.album;
    case "release_artist":
    case "album_artist":
      return m.roleReleaseArtist;
    case "track_title":
      return m.track;
    case "track_artist":
      return m.roleTrackArtist;
    case "credit":
      return m.fieldCredit;
    case "label":
      return m.fieldLabel;
    case "catalog_number":
      return m.fieldCatalogNumber;
    case "work_title":
      return m.fieldWork;
    case "work_catalog":
      return m.fieldWorkCatalog;
    case "artist_name":
      return m.artist;
    case "artist_alias":
      return m.fieldAlias;
  }
}

/** 命中艺人本身的字段与署名角色：不写说明。 */
const artistFields: ReadonlySet<MatchField> = new Set(["release_artist", "album_artist", "track_artist", "artist_name", "artist_alias"]);
const artistRoles: ReadonlySet<MatchRole> = new Set(["release_artist", "album_artist", "track_artist"]);

type SearchText = (typeof searchMessages)["en"];

function labelOf(match: SearchMatchDTO, m: SearchText): string {
  if (match.field === "credit" && match.role !== null) return roleName(match.role, m);
  return fieldName(match.field, m);
}

/** 一段显示的文字拆成单个名字：多位艺人写在一起时（“甲 / 乙”“甲、乙”），命中其中一位也算已经显示。 */
function shownParts(shown: readonly string[]): Set<string> {
  const parts = new Set<string>();
  for (const text of shown) {
    parts.add(text.trim());
    for (const part of text.split(/\s*[/、;；]\s*/)) if (part.trim() !== "") parts.add(part.trim());
  }
  return parts;
}

/**
 * 一条结果的命中说明；不需要说明时是 null。命中艺人本身时不写；shown 是这一行已经显示的文字（标题、艺人、专辑名）：
 * 命中的原文就是其中之一（或多位艺人里的一位）时也不再重复。
 */
export function matchNote(match: SearchMatchDTO, shown: readonly string[]): string | null {
  if (artistFields.has(match.field) || (match.field === "credit" && match.role !== null && artistRoles.has(match.role))) return null;
  const text = match.original;
  if (text.trim() === "" || shownParts(shown).has(text.trim())) return null;
  const m = messagesFor(searchMessages);
  return m.matchNote(labelOf(match, m), text);
}
