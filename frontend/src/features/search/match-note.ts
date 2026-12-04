import type { MatchField, MatchRole, SearchMatchDTO } from "./api/decoders";

// “匹配到了什么”的小字：命中的不是这一行已经显示的文字时（例如作曲者、厂牌、编号），用一小段“字段：原文”说明，
// 不加别的解释，不做高亮（规范化会改变字数，按偏移高亮会错位）。
// 命中的是艺人本身（专辑艺人、曲目艺人、艺人名、别名）时不写：结果行已经写着艺人，再写一遍“专辑艺人：周杰伦”“别名：周杰伦”没有信息。

// 发行艺人与专辑艺人都叫“专辑艺人”（I6）。
const roleNames: Readonly<Record<MatchRole, string>> = {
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

const fieldNames: Readonly<Record<MatchField, string>> = {
  release_title: "专辑",
  release_artist: "专辑艺人",
  album_artist: "专辑艺人",
  track_title: "曲目",
  track_artist: "曲目艺人",
  credit: "署名",
  label: "厂牌",
  catalog_number: "编号",
  work_title: "作品",
  work_catalog: "作品编号",
  artist_name: "艺人",
  artist_alias: "别名",
};

/** 命中艺人本身的字段与署名角色：不写说明。 */
const artistFields: ReadonlySet<MatchField> = new Set(["release_artist", "album_artist", "track_artist", "artist_name", "artist_alias"]);
const artistRoles: ReadonlySet<MatchRole> = new Set(["release_artist", "album_artist", "track_artist"]);

function labelOf(match: SearchMatchDTO): string {
  if (match.field === "credit" && match.role !== null) return roleNames[match.role];
  return fieldNames[match.field];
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
  return `${labelOf(match)}：${text}`;
}
