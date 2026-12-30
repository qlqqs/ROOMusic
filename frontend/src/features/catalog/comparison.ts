import { dsdRateName } from "../../shared/lib/dsd";
import { formatDuration } from "../../shared/lib/duration";
import type { AudioFormatDTO, ComparedReleaseDTO } from "./api/decoders";
import { albumArtistOf, discsAndTracksText, formatGenres, mediaText, trimmed } from "./format";
import { codecLabel } from "./labels";
import { labelReleases, type ReleaseLabel } from "./release-label";
import { messagesFor, punct } from "../../shared/i18n";
import { catalogMessages } from "./messages";

// 发行对比的数据模型：每个发行一列，以正在查看的发行为基准。只做显示规则（哪些项相同、哪些格与基准不同、写成什么样子），
// 不做任何质量判断：音频格式只列出编码与参数，不排名，也不称“最高音质”。

/** 采样率按千赫兹显示，去掉多余的小数：44100 写 44.1 kHz，48000 写 48 kHz，22050 写 22.05 kHz。 */
export function formatSampleRate(hertz: number): string {
  return `${kilohertz(hertz)} kHz`;
}

const kilohertz = (hertz: number): string => String(Number((hertz / 1000).toFixed(3)));

/** 一种音频格式的完整写法：“FLAC · 24 bit / 96 kHz”，DSD 写“DSD（DSF） · DSD64”。没有的参数省略，编码与参数都未知时写“参数未知”。 */
export function audioFormatText(format: Pick<AudioFormatDTO, "codec" | "bit_depth" | "sample_rate">): string {
  const m = messagesFor(catalogMessages);
  const dsd = format.sample_rate === null ? null : dsdRateName(format.sample_rate);
  const parameters = dsd ?? [format.bit_depth === null ? null : `${format.bit_depth} bit`, format.sample_rate === null ? null : formatSampleRate(format.sample_rate)]
    .filter((part) => part !== null)
    .join(" / ");
  const parts = [format.codec === null ? null : codecLabel(format.codec), parameters === "" ? null : parameters].filter((part) => part !== null);
  return parts.length === 0 ? m.paramsUnknown : parts.join(m.metaJoin);
}

/** 音频参数的短写法（对比格里的大号数字）：“24/96”“16/44.1”，DSD 写“DSD64”；只知道一项时带单位，都不知道时为空。 */
export function audioSpecText(format: Pick<AudioFormatDTO, "bit_depth" | "sample_rate">): string {
  const dsd = format.sample_rate === null ? null : dsdRateName(format.sample_rate);
  if (dsd !== null) return dsd;
  if (format.bit_depth !== null && format.sample_rate !== null) return `${format.bit_depth}/${kilohertz(format.sample_rate)}`;
  if (format.sample_rate !== null) return formatSampleRate(format.sample_rate);
  return format.bit_depth === null ? "" : `${format.bit_depth} bit`;
}

/** 行与“相同”里各项的键；界面按它选图标。 */
export type FactKey = "title" | "album_artist" | "media" | "source_type" | "media_type" | "formats" | "codec" | "content" | "label" | "genre" | "ids";

/** 一种音频格式：spec 是大号数字（参数未知时是编码或“参数未知”），codec 只在各发行的编码不全相同时给出，tracks 只在一个发行有多种格式时给出。 */
export type AudioEntry = { spec: string; codec: string | null; tracks: number | null; text: string };

export type ContentValue = {
  /** 总时长的文字；至少一首曲目的时长未知时为 null（接口保证）。 */
  duration: string | null;
  /** 碟曲数的短写法（“2 张碟 · 11 首”）。 */
  counts: string;
  /** 时长占各发行中最长时长的比例（0–1），画长度条；时长未知时为 null。 */
  share: number | null;
  /** 曲目数减去基准的曲目数；基准列与相同时为 null。 */
  delta: number | null;
  /** 完整写法（读屏用，也是比较的依据）：时长未知时写“时长未知”。 */
  text: string;
};

export type CellValue =
  | { kind: "text"; text: string }
  | { kind: "audio"; entries: readonly AudioEntry[] }
  | { kind: "content"; content: ContentValue }
  | { kind: "ids"; catalogNumber: string | null; barcode: string | null };

export type ComparisonCell = {
  /** 这个发行的值；没有值时为 null（界面写“—”）。 */
  value: CellValue | null;
  /** 与基准列的值不同；基准列自己与编号行永远是 false。 */
  differs: boolean;
};

export type ComparisonRow = { key: FactKey; label: string; cells: readonly ComparisonCell[] };

/** 所有发行都有、而且都相同的一项，收进顶部的“相同”一行。 */
export type SharedFact = { key: FactKey; label: string; text: string };

export type ComparisonColumn = { id: string; label: ReleaseLabel };

export type ComparisonModel = {
  columns: readonly ComparisonColumn[];
  /** 基准列：正在查看的发行；它不在对比数据里时是第一列。 */
  baseline: number;
  /** 正在查看的发行所在的列；不在对比数据里（例如对话框打开期间重扫）时为 null，界面不写“正在查看”。 */
  current: number | null;
  shared: readonly SharedFact[];
  /** 有差别的行，顺序固定：标题、专辑艺人、介质、音频、时长与曲目、厂牌、流派、编号与条码。 */
  rows: readonly ComparisonRow[];
};

const mediaKey = (value: string | null): string => mediaText(trimmed(value));

const textValue = (value: string): CellValue | null => (value === "" ? null : { kind: "text", text: value });

/** 一个发行的音频格式逐项写出（比较与“相同”用）；有多种格式时每项注明曲目数，只有一种时它就是全部曲目。 */
function formatsKey(formats: readonly AudioFormatDTO[]): string {
  const m = messagesFor(catalogMessages);
  return formats.map((format) => (formats.length > 1 ? m.formatWithTracks(audioFormatText(format), format.track_count) : audioFormatText(format))).join(punct().item);
}

/** 每个发行都记录了格式、且所有格式都是同一种编码时返回它的显示名，否则为 null（没记录格式的发行不能算作相同）。 */
function sharedCodecOf(releases: readonly ComparedReleaseDTO[]): string | null {
  if (releases.some((release) => release.formats.length === 0)) return null;
  const codecs = new Set(releases.flatMap((release) => release.formats.map((format) => format.codec)));
  const [only] = codecs;
  return codecs.size === 1 && only !== undefined && only !== null ? codecLabel(only) : null;
}

function audioEntries(formats: readonly AudioFormatDTO[], sharedCodec: string | null): AudioEntry[] {
  const m = messagesFor(catalogMessages);
  return formats.map((format) => {
    const full = audioFormatText(format);
    const spec = audioSpecText(format);
    const codec = format.codec === null ? null : codecLabel(format.codec);
    return {
      // 参数未知时大号数字写编码（或“参数未知”），下面就不再写一遍编码。
      spec: spec !== "" ? spec : (codec ?? m.paramsUnknown),
      codec: spec === "" || sharedCodec !== null ? null : codec,
      tracks: formats.length > 1 ? format.track_count : null,
      text: formats.length > 1 ? m.formatWithTracks(full, format.track_count) : full,
    };
  });
}

/**
 * 对比的模型。基准是正在查看的发行（currentId），不在数据里时是第一列。
 * 每一项按显示文字比较（没有值与有值也算不同）：所有发行都没有值的项不出现；都有且都相同的进“相同”（标题与专辑艺人此时不出现，
 * 它们已经是页面的标题）；其余成为一行，与基准不同的格 differs 为真。编号与条码各发行本来就不同，永远成行、不标不同。
 * 来源类型与介质类型的写法在每个发行里都相同时合成一项“介质”，与侧栏一致。
 */
export function comparisonModel(releases: readonly ComparedReleaseDTO[], currentId: string): ComparisonModel {
  const m = messagesFor(catalogMessages);
  const found = releases.findIndex((release) => release.id === currentId);
  const baseline = found === -1 ? 0 : found;
  const shared: SharedFact[] = [];
  const rows: ComparisonRow[] = [];

  /** kind：fact 相同时进“相同”；differing 只在不同时成行；identifiers 永远成行、不标不同。 */
  function place(key: FactKey, label: string, keys: readonly string[], values: readonly (CellValue | null)[], kind: "fact" | "differing" | "identifiers") {
    if (keys.every((entry) => entry === "")) return;
    const same = keys.every((entry) => entry === keys[0]);
    if (same && kind === "differing") return;
    if (same && kind === "fact") {
      shared.push({ key, label, text: keys[0] ?? "" });
      return;
    }
    const base = keys[baseline];
    rows.push({ key, label, cells: values.map((value, index) => ({ value, differs: kind !== "identifiers" && index !== baseline && keys[index] !== base })) });
  }

  const titles = releases.map((release) => trimmed(release.title));
  place("title", m.title, titles, titles.map(textValue), "differing");
  const artists = releases.map((release) => trimmed(albumArtistOf(release)));
  place("album_artist", m.albumArtist, artists, artists.map(textValue), "differing");

  const sources = releases.map((release) => mediaKey(release.source_type));
  const media = releases.map((release) => mediaKey(release.media_type));
  if (sources.every((source, index) => source === media[index])) {
    place("media", m.medium, media, media.map(textValue), "fact");
  } else {
    place("source_type", m.sourceType, sources, sources.map(textValue), "fact");
    place("media_type", m.mediaType, media, media.map(textValue), "fact");
  }

  const sharedCodec = sharedCodecOf(releases);
  const formats = releases.map((release) => formatsKey(release.formats));
  const before = shared.length;
  place("formats", m.audio, formats, releases.map((release) => (release.formats.length === 0 ? null : { kind: "audio", entries: audioEntries(release.formats, sharedCodec) })), "fact");
  // 整行相同时“相同”里已经写了编码；参数不同、编码相同时，编码单独进“相同”。
  if (sharedCodec !== null && shared.length === before) shared.push({ key: "codec", label: m.codec, text: sharedCodec });

  const durations = releases.map((release) => (release.duration_seconds === null ? null : formatDuration(release.duration_seconds)));
  const longest = Math.max(0, ...releases.map((release) => release.duration_seconds ?? 0));
  const baseTracks = releases[baseline]?.track_count ?? 0;
  const contents = releases.map((release, index) => {
    const counts = discsAndTracksText(release);
    const duration = durations[index] ?? null;
    return {
      duration,
      counts,
      share: release.duration_seconds === null || longest === 0 ? null : release.duration_seconds / longest,
      delta: index === baseline || release.track_count === baseTracks ? null : release.track_count - baseTracks,
      text: [duration ?? m.durationUnknown, counts].join(m.metaJoin),
    } satisfies ContentValue;
  });
  place("content", m.durationAndTracks, contents.map((content) => content.text), contents.map((content) => ({ kind: "content", content })), "fact");

  const labelsText = releases.map((release) => trimmed(release.label));
  place("label", m.label, labelsText, labelsText.map(textValue), "fact");
  const genres = releases.map((release) => trimmed(formatGenres(release.genres)));
  place("genre", m.genre, genres, genres.map(textValue), "fact");

  const ids = releases.map((release) => ({ catalogNumber: trimmed(release.catalog_number) || null, barcode: trimmed(release.barcode) || null }));
  place(
    "ids",
    m.identifiers,
    ids.map((entry) => [entry.catalogNumber ?? "", entry.barcode ?? ""].join("\n").trim()),
    ids.map((entry) => (entry.catalogNumber === null && entry.barcode === null ? null : { kind: "ids", ...entry })),
    "identifiers",
  );

  return {
    columns: labelReleases(releases).map(({ release, label }) => ({ id: release.id, label })),
    baseline,
    current: found === -1 ? null : found,
    shared,
    rows,
  };
}
