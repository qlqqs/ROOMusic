// 署名角色与证据词表的中文名。清单按 2026-10-02 后端实际写入的取值逐一核对：
// 署名角色见 internal/library/parser/parser.go 的 setAudioTag，字段、来源、可信度、处理方式与原因码见 internal/catalog/organizer.go
// 和 internal/library/parser，归组类型是 organizer.go 的 CandidateKind。
// 接口把它们都按字符串返回：后端新增取值不会让页面出错，未知值原样显示（这些取值只含小写字母、数字与下划线，可以安全显示）。
// 每张表是中英两份词条，显示时按当前语言取。
import { defineMessages, type MessageCatalog, messagesFor } from "../../shared/i18n";

function labeller(catalog: MessageCatalog<Readonly<Record<string, string>>>): (value: string) => string {
  return (value) => {
    const names: Readonly<Record<string, string>> = messagesFor(catalog);
    return Object.hasOwn(names, value) ? (names[value] ?? value) : value;
  };
}

/** 署名角色（专辑级与曲目级共用）。 */
const CREDIT_ROLE_NAMES = defineMessages({
  zh: {
    album_artist: "专辑艺人",
    lyricist: "作词",
    composer: "作曲",
    arranger: "编曲",
    conductor: "指挥",
    performer: "演奏",
    producer: "制作人",
  },
  en: {
    album_artist: "Album artist",
    lyricist: "Lyricist",
    composer: "Composer",
    arranger: "Arranger",
    conductor: "Conductor",
    performer: "Performer",
    producer: "Producer",
  },
});

export const creditRoleLabel = labeller(CREDIT_ROLE_NAMES);

/** 署名角色的键：中文名（“作曲”）或键本身（“composer”）都认，大小写不论；不认识的写法转成小写原样用。 */
export function creditRoleKey(text: string): string {
  const trimmed = text.trim();
  // 两种语言的名称都认（用户可能按另一种语言输入）。
  const byName = [...Object.entries(CREDIT_ROLE_NAMES["zh-CN"]), ...Object.entries(CREDIT_ROLE_NAMES.en)].find(([, name]) => name === trimmed);
  return byName === undefined ? trimmed.toLowerCase() : byName[0];
}

/** 署名的细分：乐器与工种的规范键（后端 metadata/credit_roles.go）；其余是标签或歌词里的原写法，原样显示。 */
export const creditDetailLabel = labeller(
  defineMessages({
    zh: {
    violin: "小提琴",
    viola: "中提琴",
    cello: "大提琴",
    double_bass: "低音提琴",
    bass: "贝斯",
    guitar: "吉他",
    piano: "钢琴",
    keyboards: "键盘",
    organ: "管风琴",
    harpsichord: "羽管键琴",
    synthesizer: "合成器",
    drums: "鼓",
    percussion: "打击乐",
    flute: "长笛",
    clarinet: "单簧管",
    oboe: "双簧管",
    bassoon: "巴松管",
    saxophone: "萨克斯",
    trumpet: "小号",
    trombone: "长号",
    horn: "圆号",
    harp: "竖琴",
    erhu: "二胡",
    pipa: "琵琶",
    guzheng: "古筝",
    dizi: "笛子",
    vocals: "演唱",
    backing_vocals: "和声",
    choir: "合唱",
    orchestra: "乐团",
    mix: "混音",
    mastering: "母带",
    recording: "录音",
    remix: "重混",
    dj_mix: "DJ 混音",
    programming: "编程",
    libretto: "剧本",
    },
    en: {
      violin: "Violin",
      viola: "Viola",
      cello: "Cello",
      double_bass: "Double bass",
      bass: "Bass",
      guitar: "Guitar",
      piano: "Piano",
      keyboards: "Keyboards",
      organ: "Organ",
      harpsichord: "Harpsichord",
      synthesizer: "Synthesizer",
      drums: "Drums",
      percussion: "Percussion",
      flute: "Flute",
      clarinet: "Clarinet",
      oboe: "Oboe",
      bassoon: "Bassoon",
      saxophone: "Saxophone",
      trumpet: "Trumpet",
      trombone: "Trombone",
      horn: "Horn",
      harp: "Harp",
      erhu: "Erhu",
      pipa: "Pipa",
      guzheng: "Guzheng",
      dizi: "Dizi",
      vocals: "Vocals",
      backing_vocals: "Backing vocals",
      choir: "Choir",
      orchestra: "Orchestra",
      mix: "Mixing",
      mastering: "Mastering",
      recording: "Recording",
      remix: "Remix",
      dj_mix: "DJ mix",
      programming: "Programming",
      libretto: "Libretto",
    },
  }),
);

/** 取值来历里的字段（统一字段名，与 field_layers、provenance 的键相同）。 */
export const evidenceFieldLabel = labeller(
  defineMessages({
    zh: {
    // 模型答复里找不到目标或字段的建议，挂在范围首个版本上。
    model_output: "模型答复",
    title: "标题",
    album_title: "专辑名",
    artist: "艺人",
    album_artist: "专辑艺人",
    year: "年份",
    release_date: "发行日期",
    first_release_date: "首发日期",
    genre: "流派",
    label: "厂牌",
    catalog_number: "编号",
    edition: "版本说明",
    barcode: "条码",
    album_types: "类型",
    source_type: "来源类型",
    media_type: "介质类型",
    country: "地区",
    status: "发行状态",
    packaging: "包装",
    language: "语言",
    script: "文字",
    release_group_title: "发行组标题",
    media_formats: "碟格式",
    disc_ids: "碟 ID",
    artwork: "封面",
    role_credits: "角色署名",
    track_number: "曲号",
    disc_number: "碟号",
    duration_ms: "时长",
    lyrics: "歌词",
    isrc: "ISRC",
    recording_title: "录音标题",
    works: "作品",
    },
    en: {
      model_output: "Model response",
      title: "Title",
      album_title: "Album title",
      artist: "Artist",
      album_artist: "Album artist",
      year: "Year",
      release_date: "Release date",
      first_release_date: "First release date",
      genre: "Genre",
      label: "Label",
      catalog_number: "Catalog no.",
      edition: "Edition",
      barcode: "Barcode",
      album_types: "Type",
      source_type: "Source type",
      media_type: "Media type",
      country: "Country",
      status: "Release status",
      packaging: "Packaging",
      language: "Language",
      script: "Script",
      release_group_title: "Release group title",
      media_formats: "Disc formats",
      disc_ids: "Disc IDs",
      artwork: "Artwork",
      role_credits: "Role credits",
      track_number: "Track no.",
      disc_number: "Disc no.",
      duration_ms: "Duration",
      lyrics: "Lyrics",
      isrc: "ISRC",
      recording_title: "Recording title",
      works: "Works",
    },
  }),
);

/** 取值来历里的层：页面显示的值来自哪一层。外部层的来源名另写（如 MusicBrainz）。 */
export const fieldLayerName = labeller(
  defineMessages({
    zh: {
    manual: "人工修改",
    model: "模型修正",
    scan: "扫描",
    external: "外部信息",
    program: "程序推断",
    },
    en: {
      manual: "Manual edit",
      model: "Model correction",
      scan: "Scan",
      external: "External information",
      program: "Inferred",
    },
  }),
);

/** 某一层的值为什么没有用上：失效的原因，或排在后面的原因。 */
export const layerReasonLabel = labeller(
  defineMessages({
    zh: {
    stale: "文件已更改，此值已过期",
    withdrawn: "已撤回",
    scope_invalid: "所属的修正已失效",
    invalid_value: "值的格式无效",
    placeholder: "扫描到的是占位文字",
    low_trust_source: "扫描来源不可靠",
    less_precise: "本地日期不够精确，与外部信息同年，显示外部信息的完整日期",
    },
    en: {
      stale: "The file changed, so this value is out of date",
      withdrawn: "Withdrawn",
      scope_invalid: "The correction it belongs to is no longer valid",
      invalid_value: "Invalid value format",
      placeholder: "The scanned value is placeholder text",
      low_trust_source: "The scanned source isn't reliable",
      less_precise: "The local date is less precise and in the same year as the external information, so the full external date is shown",
    },
  }),
);

/** 取值的出处。带 fallback 的是整理时没有找到可靠来源、退而采用的推断。 */
export const evidenceSourceLabel = labeller(
  defineMessages({
    zh: {
    tag: "音频标签",
    folder: "目录名",
    folder_structure: "目录结构",
    cue_sheet: "CUE 文件（专辑）",
    cue_track: "CUE 文件（分轨）",
    rip_log: "抓轨日志",
    compilation: "合辑",
    folder_fallback: "目录名（推断）",
    filename_fallback: "文件名（推断）",
    path_order_fallback: "路径顺序（推断）",
    display_fallback: "默认显示值（推断）",
    default_fallback: "默认值（推断）",
    // 曲目字段的出处：读到标签的文件格式与标签块。
    flac_vorbis_comment: "FLAC 标签",
    ogg_vorbis_comment: "Ogg 标签",
    opus_tags: "Opus 标签",
    mp3_id3v2: "MP3 标签（ID3v2）",
    mp3_id3v1: "MP3 标签（ID3v1）",
    ape_apev2: "APE 标签",
    wavpack_apev2: "WavPack 标签",
    wav_info: "WAV 信息块",
    cue: "CUE 文件",
    cue_virtual: "CUE 分轨",
    },
    en: {
      tag: "Audio tag",
      folder: "Folder name",
      folder_structure: "Folder structure",
      cue_sheet: "CUE file (album)",
      cue_track: "CUE file (track)",
      rip_log: "Rip log",
      compilation: "Compilation",
      folder_fallback: "Folder name (inferred)",
      filename_fallback: "File name (inferred)",
      path_order_fallback: "Path order (inferred)",
      display_fallback: "Default display value (inferred)",
      default_fallback: "Default value (inferred)",
      flac_vorbis_comment: "FLAC tags",
      ogg_vorbis_comment: "Ogg tags",
      opus_tags: "Opus tags",
      mp3_id3v2: "MP3 tags (ID3v2)",
      mp3_id3v1: "MP3 tags (ID3v1)",
      ape_apev2: "APE tags",
      wavpack_apev2: "WavPack tags",
      wav_info: "WAV info chunk",
      cue: "CUE file",
      cue_virtual: "CUE track",
    },
  }),
);

export const confidenceLabel = labeller(
  defineMessages({
    zh: {
    high: "高",
    medium: "中",
    low: "低",
    },
    en: {
      high: "High",
      medium: "Medium",
      low: "Low",
    },
  }),
);

/** 字段证据与归组证据里的原因码。 */
export const reasonCodeLabel = labeller(
  defineMessages({
    zh: {
    field_missing: "未找到此字段",
    inconsistent_candidates: "候选值互相不一致",
    inferred_value: "取值由推断得到",
    same_directory_conflict: "同一目录中的内容无法确定归属",
    // 同一字段几首不一致、又没有明确多数时不填（ADR 0009 第 3.3 节）。
    tied_candidates: "有冲突：多首曲目的取值票数相同，未填写",
    // 模型修正没有通过核对的原因（backend/internal/curation/fill_verify.go）：待核实的值已写入，这里说明哪里没核对上。
    invalid_source: "出处的格式无效",
    unknown_source_file: "引用的文件不存在",
    unknown_source_directory: "引用的目录不存在",
    invalid_target_or_field: "目标或字段无效",
    invalid_split: "拆分的格式无效",
    split_mismatch: "拆分后无法还原原文",
    stored_single_artist: "扫描已将此名称记为一人",
    album_type_unknown: "无法识别专辑类型",
    invalid_value: "不在可识别的取值里",
    invalid_date: "日期无效",
    invalid_year: "年份无效",
    invalid_isrc: "ISRC 写法无效",
    invalid_genre: "流派未按每行一个值填写",
    year_conflict: "与年份不一致",
    duplicate_field: "同一字段重复提交",
    empty_value_or_quote: "值或引文为空",
    quote_not_found: "引文在出处里找不到",
    value_not_in_quote: "值不在引文里",
    unknown_path_segment: "路径段不存在",
    unsupported_transformation: "改写超出允许范围",
    real_tag_replacement: "改写了已有的真实标签",
    album_artist_reused_fragment: "专辑名与艺人用了同一段文字",
    album_artist_track_roster: "专辑艺人取自曲目艺人名单",
    },
    en: {
      field_missing: "This field wasn't found",
      inconsistent_candidates: "The candidate values disagree",
      inferred_value: "The value was inferred",
      same_directory_conflict: "Can't tell which album files in the same folder belong to",
      tied_candidates: "Conflict: tracks have tied values, so it was left blank",
      invalid_source: "Invalid source format",
      unknown_source_file: "The referenced file doesn't exist",
      unknown_source_directory: "The referenced folder doesn't exist",
      invalid_target_or_field: "Invalid target or field",
      invalid_split: "Invalid split format",
      split_mismatch: "The split can't be joined back into the original",
      stored_single_artist: "The scan recorded this name as one artist",
      album_type_unknown: "Unrecognized album type",
      invalid_value: "Not a recognized value",
      invalid_date: "Invalid date",
      invalid_year: "Invalid year",
      invalid_isrc: "Invalid ISRC",
      invalid_genre: "Genres must be one per line",
      year_conflict: "Doesn't match the year",
      duplicate_field: "The same field was submitted twice",
      empty_value_or_quote: "The value or quote is empty",
      quote_not_found: "The quote isn't in the source",
      value_not_in_quote: "The value isn't in the quote",
      unknown_path_segment: "The path segment doesn't exist",
      unsupported_transformation: "The rewrite goes beyond what's allowed",
      real_tag_replacement: "Rewrote an existing real tag",
      album_artist_reused_fragment: "The album title and artist use the same text",
      album_artist_track_roster: "The album artist was taken from the track artist list",
    },
  }),
);

/** 归组方式：整理时怎样把一批音频文件判定为同一个发行版本。 */
export const candidateKindLabel = labeller(
  defineMessages({
    zh: {
    ordinary_directory: "普通目录",
    strict_multidisc: "多碟目录结构",
    box_leaf: "套装里的子目录",
    same_dir_split: "同一目录中拆分",
    format_split: "同一目录按格式分开",
    loose_album: "散放的专辑",
    loose_unknown: "散放的未知文件",
    },
    en: {
      ordinary_directory: "Regular folder",
      strict_multidisc: "Multi-disc folder structure",
      box_leaf: "Subfolder in a box set",
      same_dir_split: "Split within one folder",
      format_split: "Split by format within one folder",
      loose_album: "Loose album",
      loose_unknown: "Loose unknown files",
    },
  }),
);

/**
 * 音频编码的显示名。清单按扫描器写入的取值核对（internal/library/parser/parser.go 的 Codec；WAV 按格式标签区分 pcm、ieee_float 与 wav_extensible；
 * WavPack 按块头标志区分整数、混合、浮点与 DSD；AIFF 按 AIFC 压缩类型区分整数与浮点）。
 * 接口按字符串返回，未知取值原样显示（如其他压缩类型的 aifc_*）。
 */
export const codecLabel = labeller(
  defineMessages({
    zh: {
    flac: "FLAC",
    alac: "ALAC",
    aac: "AAC",
    mp3: "MP3",
    vorbis: "Vorbis",
    opus: "Opus",
    wav: "WAV",
    pcm: "WAV（PCM）",
    ieee_float: "WAV（浮点）",
    wav_extensible: "WAV（扩展格式）",
    ape: "APE",
    wavpack: "WavPack",
    wavpack_hybrid: "WavPack（有损）",
    wavpack_float: "WavPack（浮点）",
    wavpack_dsd: "WavPack（DSD）",
    aiff: "AIFF",
    dsf: "DSD（DSF）",
    dff: "DSD（DFF）",
    aiff_float: "AIFF（浮点）",
    },
    en: {
      flac: "FLAC",
      alac: "ALAC",
      aac: "AAC",
      mp3: "MP3",
      vorbis: "Vorbis",
      opus: "Opus",
      wav: "WAV",
      pcm: "WAV (PCM)",
      ieee_float: "WAV (float)",
      wav_extensible: "WAV (extensible)",
      ape: "APE",
      wavpack: "WavPack",
      wavpack_hybrid: "WavPack (lossy)",
      wavpack_float: "WavPack (float)",
      wavpack_dsd: "WavPack (DSD)",
      aiff: "AIFF",
      dsf: "DSD (DSF)",
      dff: "DSD (DFF)",
      aiff_float: "AIFF (float)",
    },
  }),
);
