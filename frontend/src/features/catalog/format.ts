import { formatDuration } from "../../shared/lib/duration";
import type { FieldJSON, ReleaseCreditDTO, ReleaseDetailDTO, ReleaseMediumDTO, ReleaseSummaryDTO } from "./api/decoders";
import { creditRoleLabel } from "./labels";
import { messagesFor, punct, regionNames } from "../../shared/i18n";
import { catalogMessages } from "./messages";

/**
 * 卡片上的一行摘要：年份、碟数（只在多于一张时写）与曲目数，用间隔号连接，写法与详情页的概况相同（“2 张碟”“12 首”）。
 * 年份未知就省略，不写占位的“未知”。接口只统计当前存在的曲目，所以这里的数字就是接口给的数字，不做推算。
 */
export function albumMeta(release: Pick<ReleaseSummaryDTO, "year" | "medium_count" | "track_count">): string {
  const m = messagesFor(catalogMessages);
  const parts: string[] = [];
  if (release.year !== null) parts.push(String(release.year));
  if (release.medium_count > 1) parts.push(m.discs(release.medium_count));
  parts.push(m.tracks(release.track_count));
  return parts.join(m.metaJoin);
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
  const m = messagesFor(catalogMessages);
  const number = medium.position >= 1 ? medium.position : index + 1;
  const title = medium.title.trim();
  return title === "" || title === DEFAULT_MEDIUM_TITLE ? m.discN(number) : m.discNTitled(number, title);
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
    .map((group) => punct().labelValue(creditRoleLabel(group.role), group.names.join(punct().list)))
    .join(punct().item);
}

/** 侧栏条目：field 是它对应的字段名（与证据、人工修正里的字段名相同），用来标出“人工修正”。 */
export type ReleaseFact = { label: string; value: string; field: string };

/** 字段的显示层：页面显示的值来自哪一层；外部层带来源名（如 musicbrainz）。扫描层不加标记。 */
export type FieldLayer = { layer: "manual" | "model" | "scan" | "external" | "program"; source?: string | undefined };

/** 一个版本（或曲目）各字段的显示层，键是统一字段名（与后端 field_layers 相同）。 */
export type FieldLayers = Readonly<Record<string, FieldLayer>>;

// 页面上沿用的旧字段名对应的统一字段名：展示的“艺人”由专辑艺人推出，类型是列表字段。
const fieldAliases: Readonly<Record<string, string>> = { artist: "album_artist", album_type: "album_types" };

/** 取字段的显示层；页面上的旧字段名先换成统一字段名（曲目的 artist 由调用方用曲目自己的 layers 取，不走别名）。 */
export function fieldLayerOf(layers: FieldLayers, field: string): FieldLayer | undefined {
  return layers[field] ?? (fieldAliases[field] === undefined ? undefined : layers[fieldAliases[field]]);
}

const externalSourceNames: Readonly<Record<string, string>> = { musicbrainz: "MusicBrainz" };

/** 外部来源的显示名；未知来源照原名显示，空名（历史记录）写“外部资料”。 */
export function externalSourceName(source: string | undefined): string {
  const m = messagesFor(catalogMessages);
  if (source === undefined || source === "") return m.externalInfo;
  return externalSourceNames[source] ?? source;
}

/** 来源标记的文字（悬停提示与读屏名）；扫描值不加标记，返回 undefined。 */
export function fieldLayerLabel(layer: FieldLayer): string | undefined {
  const m = messagesFor(catalogMessages);
  switch (layer.layer) {
    case "manual":
      return m.manualEdit;
    case "external":
      return m.fromSource(externalSourceName(layer.source));
    case "model":
      return m.modelCorrection;
    case "program":
      return m.inferred;
    default:
      return undefined;
  }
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

/** 日期按精度显示：2021、2021 年 5 月、2021 年 5 月 14 日；格式不对时原样显示。 */
export function formatReleaseDate(date: string): string {
  const m = messagesFor(catalogMessages);
  const match = /^(\d{4})(?:-(\d{2})(?:-(\d{2}))?)?$/.exec(date);
  if (match === null) return date;
  const [, year, month, day] = match;
  if (year === undefined) return date;
  if (month === undefined) return m.yearOnly(year);
  if (day === undefined) return m.yearMonth(year, Number(month));
  return m.yearMonthDay(year, Number(month), Number(day));
}

// MusicBrainz 的几个非国家代码；其余按 ISO 3166 代码由浏览器给中文名。
function specialRegion(code: string): string | undefined {
  const m = messagesFor(catalogMessages);
  return code === "XW" ? m.regionWorldwide : code === "XE" ? m.regionEurope : code === "XU" ? m.regionUnknown : undefined;
}

/** 地区代码的显示名：CN 写“中国”，XW 写“全球”；不认识的代码原样显示。 */
export function regionName(code: string): string {
  const upper = code.toUpperCase();
  const special = specialRegion(upper);
  if (special !== undefined) return special;
  try {
    return regionNames().of(upper) ?? code;
  } catch {
    return code;
  }
}

export function releaseFacts(
  release: Pick<ReleaseDetailDTO, "label" | "catalog_number" | "barcode" | "edition" | "source_type" | "media_type"> &
    Partial<Pick<ReleaseDetailDTO, "album_types" | "title" | "album_title" | "release_date" | "first_release_date" | "country">>,
): ReleaseFact[] {
  const m = messagesFor(catalogMessages);
  // 只有年份的发行日期与页头的年份重复，不列；首发日期与发行日期相同（不是再版）时不列。
  const releaseDate = release.release_date ?? null;
  const releaseDateText = releaseDate === null || releaseDate.length <= 4 ? null : formatReleaseDate(releaseDate);
  const firstDate = release.first_release_date ?? null;
  const firstDateText = firstDate === null || firstDate === releaseDate ? null : formatReleaseDate(firstDate);
  const country = release.country ?? null;
  const source = release.source_type === null ? null : mediaText(release.source_type);
  const media = release.media_type === null ? null : mediaText(release.media_type);
  // 来源与介质写法相同（数字版、整张抓轨的 CD 大多如此）时只列一行“介质”，字段仍记介质类型，人工修正标记照常显示。
  const sameMedia = source !== null && media !== null && source.trim() !== "" && source === media;
  const types = release.album_types ?? [];
  // 专辑名显示的是去掉版本说明和类型后缀后的名字，标签里的完整原名在这里留一行，与显示名相同时不列。
  const original = release.title !== undefined && release.title !== release.album_title ? release.title : null;
  const candidates: [string, string, string | null][] = [
    [m.originalTitle, "title", original],
    [m.type, "album_type", types.length === 0 ? null : formatAlbumTypes(types)],
    [m.releaseDate, "release_date", releaseDateText],
    [m.firstReleaseDate, "first_release_date", firstDateText],
    [m.country, "country", country === null ? null : regionName(country)],
    [m.label, "label", release.label],
    [m.catalogNumber, "catalog_number", release.catalog_number],
    [m.barcode, "barcode", release.barcode],
    [m.edition, "edition", release.edition],
    ...(sameMedia
      ? ([[m.medium, "media_type", media]] as [string, string, string | null][])
      : ([
          [m.sourceType, "source_type", source],
          [m.mediaType, "media_type", media],
        ] as [string, string, string | null][])),
  ];
  return candidates.flatMap(([label, field, value]) => (value === null || value.trim() === "" ? [] : [{ label, value, field }]));
}

/**
 * 介质的显示名：归一后的介质族（web、cd、vinyl、sacd、dvd、bluray、cassette）与常见标签原文按 MusicBrainz 的写法显示，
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
  dvd: "DVD",
  bluray: "Blu-ray",
  cassette: "Cassette",
};

export function mediaText(value: string): string {
  return MEDIA_NAMES[value.trim().toLowerCase().replaceAll("_", "-")] ?? value;
}

const none = "—";

function isRecord(value: FieldJSON): value is { [key: string]: FieldJSON } {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** 一个取值的文字：值按统一 JSON 编码给出，这里按字段写成页面上的样子。人工清空写“（已清空）”。 */
export function fieldValueText(field: string, value: FieldJSON): string {
  const m = messagesFor(catalogMessages);
  if (value === null) return m.cleared;
  if (typeof value === "boolean") return value ? m.yes : m.no;
  if (typeof value === "number") return field === "duration_ms" ? formatDuration(value / 1000) : String(value);
  if (typeof value === "string") {
    if (value.trim() === "") return none;
    if (field === "media_type" || field === "source_type") return mediaText(value);
    if (field === "release_date" || field === "first_release_date") return formatReleaseDate(value);
    if (field === "country") return regionName(value);
    if (field === "lyrics") return m.lyricsLines(value.split("\n").filter((line) => line.trim() !== "").length);
    return value;
  }
  if (Array.isArray(value)) {
    if (value.length === 0) return none;
    if (value.every((item) => typeof item === "string")) {
      const items = value as string[];
      return field === "album_types" ? formatAlbumTypes(items) : items.join(m.listJoin);
    }
    return value
      .map((item) => {
        if (!isRecord(item)) return fieldValueText(field, item);
        if (typeof item.name === "string") return typeof item.role === "string" ? m.roleName(creditRoleLabel(item.role), item.name) : item.name;
        if (typeof item.title === "string") return item.title;
        return JSON.stringify(item);
      })
      .join(m.itemJoin);
  }
  if (typeof value.ref === "string") return m.coverImage;
  return JSON.stringify(value);
}

/**
 * 显示文字按艺人切开：每位艺人的名字按顺序在文字里找到时，返回名字前后与之间的连接文字（长度比名字多一，如 “A feat. B” 是 ["", " feat. ", ""]），
 * 有一位找不到就返回 null（由调用方退回用“ / ”连接）。
 */
export function artistNameJoiners(text: string, names: readonly string[]): string[] | null {
  const joiners: string[] = [];
  let position = 0;
  for (const name of names) {
    const index = text.indexOf(name, position);
    if (index < 0) return null;
    joiners.push(text.slice(position, index));
    position = index + name.length;
  }
  joiners.push(text.slice(position));
  return joiners;
}
