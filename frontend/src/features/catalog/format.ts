import { formatCount } from "../../shared/lib/number";
import type { ReleaseCreditDTO, ReleaseDetailDTO, ReleaseMediumDTO, ReleaseSummaryDTO } from "./api/decoders";
import { creditRoleLabel } from "./labels";

/**
 * 卡片上的一行摘要：年份、碟数（只在多于一张时写）与曲目数，用间隔号连接，写法与详情页的概况相同（“2 张碟”“12 首”）。
 * 年份未知就省略，不写占位的“未知”。接口只统计当前存在的曲目，所以这里的数字就是接口给的数字，不做推算。
 */
export function albumMeta(release: Pick<ReleaseSummaryDTO, "year" | "medium_count" | "track_count">): string {
  const parts: string[] = [];
  if (release.year !== null) parts.push(String(release.year));
  if (release.medium_count > 1) parts.push(`${formatCount(release.medium_count)} 张碟`);
  parts.push(`${formatCount(release.track_count)} 首`);
  return parts.join(" · ");
}

/** 专辑入口的标题：模型按归组键把几个版本合成一个入口时用归组键（如“White Light/White Heat”），否则用这个版本的专辑名。 */
export function albumTitleOf(release: Pick<ReleaseSummaryDTO, "title"> & Partial<Pick<ReleaseSummaryDTO, "group_title">>): string {
  const groupTitle = release.group_title?.trim();
  return groupTitle === undefined || groupTitle === "" ? release.title : groupTitle;
}

/** 版本切换里区分版本用的名字：有版本说明时用版本说明（如“Deluxe Edition”），否则用这个版本的专辑名。 */
export function versionLabelOf(release: Pick<ReleaseSummaryDTO, "title"> & Partial<Pick<ReleaseSummaryDTO, "edition">>): string {
  const edition = release.edition?.trim();
  return edition === undefined || edition === "" ? release.title : edition;
}

/** 专辑艺人；没有专辑艺人时退回到艺人（K2）。 */
export function albumArtistOf(release: Pick<ReleaseSummaryDTO, "album_artist" | "artist">): string {
  return release.album_artist ?? release.artist;
}

/** 整张发行版本的总时长：只要有一首曲目的时长未知，或者没有曲目，就是未知（null），不拿已知部分冒充总数。 */
export function totalDuration(media: readonly Pick<ReleaseMediumDTO, "tracks">[]): number | null {
  let total = 0;
  let tracks = 0;
  for (const medium of media) {
    for (const track of medium.tracks) {
      if (track.duration_seconds === null) return null;
      total += track.duration_seconds;
      tracks += 1;
    }
  }
  return tracks === 0 ? null : total;
}

// 后端的介质标题列默认值（迁移 0002）：扫描不写介质标题，所以它几乎总是这个值，不是任何人起的名字。
const DEFAULT_MEDIUM_TITLE = "Medium";

/** 介质的小标题：“第 N 张”（碟号取 position，缺失时用顺序），介质有自己的标题时附在后面。 */
export function mediumHeading(medium: Pick<ReleaseMediumDTO, "position" | "title">, index: number): string {
  const number = medium.position >= 1 ? medium.position : index + 1;
  const title = medium.title.trim();
  return title === "" || title === DEFAULT_MEDIUM_TITLE ? `第 ${number} 张` : `第 ${number} 张 · ${title}`;
}

export type CreditGroup = { role: string; names: string[] };

/** 按角色归并署名，角色与姓名都保持接口给出的顺序。 */
export function groupCredits(credits: readonly Pick<ReleaseCreditDTO, "role" | "name">[]): CreditGroup[] {
  const groups = new Map<string, string[]>();
  for (const credit of credits) {
    const names = groups.get(credit.role);
    if (names === undefined) groups.set(credit.role, [credit.name]);
    else names.push(credit.name);
  }
  return Array.from(groups, ([role, names]) => ({ role, names }));
}

/** 曲目行里的署名：“作曲：甲、乙；指挥：丙”。没有署名时是空字符串。 */
export function creditsText(credits: readonly Pick<ReleaseCreditDTO, "role" | "name">[]): string {
  return groupCredits(credits)
    .map((group) => `${creditRoleLabel(group.role)}：${group.names.join("、")}`)
    .join("；");
}

/** 侧栏条目：field 是它对应的字段名（与证据、人工修正里的字段名相同），用来标出“人工修正”。 */
export type ReleaseFact = { label: string; value: string; field: string };

/**
 * 字段是否有人工修正。证据里的“艺人”是由专辑艺人推出的展示艺人，专辑艺人的修正同时覆盖它。
 * correctedFields 是接口给的字段名（所有登录用户可读，不含修正值的来源与操作者）。
 */
export function isFieldCorrected(correctedFields: readonly string[], field: string): boolean {
  return correctedFields.includes(field) || (field === "artist" && correctedFields.includes("album_artist"));
}

/** 一个版本的字段来源标记：人工修正过的字段名与显示的值来自自动整理的字段名（后者没有时为 undefined）。 */
export type FieldMarks = { corrected: readonly string[]; auto: readonly string[] | undefined };

/** 从版本详情或对比里取字段来源标记。 */
export function fieldMarksOf(release: { corrected_fields: readonly string[]; auto_fields?: readonly string[] | undefined }): FieldMarks {
  return { corrected: release.corrected_fields, auto: release.auto_fields };
}

/**
 * 字段显示的值是否来自自动整理（M7 E1）：autoFields 是接口给的字段名（没有人工修正、有自动值）；人工修正优先，所以同一字段有人工修正时不算。
 * 专辑艺人的自动值同时覆盖展示的“艺人”，与 isFieldCorrected 的规则相同。
 */
export function isFieldAutoFilled(autoFields: readonly string[] | undefined, correctedFields: readonly string[], field: string): boolean {
  if (autoFields === undefined || isFieldCorrected(correctedFields, field)) return false;
  return autoFields.includes(field) || (field === "artist" && autoFields.includes("album_artist"));
}

/** 专辑的流派：“国语流行乐 · 台语流行乐”；没有流派时是空字符串。 */
export function formatGenres(genres: readonly string[]): string {
  return genres.join(" · ");
}

/**
 * 侧栏“此版本”的条目：厂牌、编号、条码、版本说明、来源类型与介质类型。没有值的条目不列出，
 * 不写“未知”：很多资料库的文件根本没有这些标签，满屏的“未知”只是噪声。流派已经写在页头的概况里，这里不重复。
 */
/** MusicBrainz 发行组的主类型与副类型（与后端 catalog 包的类型表一致，顺序就是规范顺序）。两张表没有重名。 */
export const ALBUM_PRIMARY_TYPES = ["Album", "Single", "EP", "Broadcast", "Other"] as const;
export const ALBUM_SECONDARY_TYPES = [
  "Compilation",
  "Soundtrack",
  "Spokenword",
  "Interview",
  "Audiobook",
  "Audio drama",
  "Live",
  "Remix",
  "DJ-mix",
  "Mixtape/Street",
  "Demo",
  "Field recording",
] as const;

/** 专辑类型的显示：与 MusicBrainz 网站相同，主副类型用“ + ”连接，如“Album + Live”。 */
export function formatAlbumTypes(types: readonly string[]): string {
  return types.join(" + ");
}

export function releaseFacts(
  release: Pick<ReleaseDetailDTO, "label" | "catalog_number" | "barcode" | "edition" | "source_type" | "media_type"> & Partial<Pick<ReleaseDetailDTO, "album_types">>,
): ReleaseFact[] {
  const source = release.source_type === null ? null : mediaText(release.source_type);
  const media = release.media_type === null ? null : mediaText(release.media_type);
  // 来源与介质写法相同（数字版、整张抓轨的 CD 大多如此）时只列一行“介质”，字段仍记介质类型，人工修正标记照常显示。
  const sameMedia = source !== null && media !== null && source.trim() !== "" && source === media;
  const types = release.album_types ?? [];
  const candidates: [string, string, string | null][] = [
    ["类型", "album_type", types.length === 0 ? null : formatAlbumTypes(types)],
    ["厂牌", "label", release.label],
    ["编号", "catalog_number", release.catalog_number],
    ["条码", "barcode", release.barcode],
    ["版本说明", "edition", release.edition],
    ...(sameMedia
      ? ([["介质", "media_type", media]] as [string, string, string | null][])
      : ([
          ["来源类型", "source_type", source],
          ["介质类型", "media_type", media],
        ] as [string, string, string | null][])),
  ];
  return candidates.flatMap(([label, field, value]) => (value === null || value.trim() === "" ? [] : [{ label, value, field }]));
}

/**
 * 介质的显示名：扫描归一后的值（web、cd、vinyl、sacd）与常见标签原文按 MusicBrainz 的写法显示，
 * 与程序整理比对介质用的是同一组家族；不认识的原文原样显示。只改显示，存储与接口里的值不变。
 */
const MEDIA_NAMES: Record<string, string> = {
  web: "Digital Media",
  "web-dl": "Digital Media",
  webdl: "Digital Media",
  download: "Digital Media",
  digital: "Digital Media",
  "digital media": "Digital Media",
  cd: "CD",
  "compact disc": "CD",
  vinyl: "Vinyl",
  lp: "Vinyl",
  sacd: "SACD",
};

export function mediaText(value: string): string {
  return MEDIA_NAMES[value.trim().toLowerCase().replaceAll("_", "-")] ?? value;
}
