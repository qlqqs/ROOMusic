import {
  Activity,
  Archive,
  AudioWaveform,
  ArrowUpDown,
  Ban,
  BookOpen,
  Bookmark,
  BookmarkMinus,
  BookmarkPlus,
  Bug,
  Cast,
  CircleCheck,
  CircleX,
  Clock,
  ClipboardCheck,
  Cpu,
  Database,
  Disc3,
  EyeOff,
  FileInput,
  FileSearch,
  FileText,
  FolderInput,
  FolderOpen,
  FolderTree,
  Globe,
  Heart,
  KeyRound,
  History,
  Layers,
  Library,
  Link,
  Link2,
  ListFilter,
  ListMinus,
  ListMusic,
  ListOrdered,
  ListPlus,
  Lock,
  LogOut,
  Merge,
  MessageCircleQuestion,
  MicVocal,
  Minus,
  Newspaper,
  Pencil,
  PenLine,
  Pin,
  Play,
  Plus,
  Power,
  Puzzle,
  Radio,
  RefreshCw,
  Repeat,
  RotateCcw,
  ScanLine,
  Search,
  Server,
  Settings,
  Split,
  Square,
  Star,
  Tags,
  ThumbsDown,
  ThumbsUp,
  Trash2,
  Undo2,
  User,
  Volume2,
  Wrench,
  type LucideIcon,
} from "lucide-react";
import { isUuid } from "../../shared/lib/ids";
import { formatDate } from "../../shared/lib/time";
import type { PlanItemDTO } from "./api/decoders";
import type { StewardDataScope } from "./context/host";
import { NATIVE_SEARCH } from "./run/reduce";
import { messagesFor } from "../../shared/i18n";
import { stewardMessages, type CountUnit } from "./messages";

const t = () => messagesFor(stewardMessages);
type DoneKey = Extract<keyof ReturnType<typeof t>, `done${string}`>;

// 过程条目的显示：工具的中文名称、图标，以及从输入与输出里取“主要参数”和“结果”的规则（工具清单见后端合同第 3 节）。
// 只读工具 16 个（C2）；C5 加了播放、队列、播放历史、收藏与歌单的工具；C6 加了曲库与艺人的治理工具（管理员，修改前要确认）。
// C8 加了联网的四个工具（网页搜索、读取网页、MusicBrainz 的搜索与读取）与模型自带搜索的条目（NATIVE_SEARCH）：
// 只显示查询词与访问的域名，不显示完整地址（查询串可能带别的内容）。
// C9 加了诊断、应用配置与个人播放设置的工具：配置类的修改不能撤销，确认卡片上会标明。
// C10 加了记忆的三个工具（只作用于本人）：记下或改写、删除之后让设置页的记忆列表重读。
// 单张专辑整理（2026-11）加了列目录、读文件、读技能三个只读工具，以及建立 MusicBrainz 对应、重新归组两个修改工具。
// 参数与标题来自曲库、个人数据与外部网页，是不可信文本，只按文本节点渲染。

/** 工具改动的数据：app 负责的几类（StewardDataScope），加上管家自己的记忆（C10，由 steward 自己刷新）。 */
export type ToolDataScope = StewardDataScope | "memories";

type ToolLabel = {
  label: string;
  icon: LucideIcon;
  /** 数量的单位；没有时不显示数量。函数形式按输入决定（搜索的类型、收藏的种类）。 */
  unit?: CountUnit | ((input: unknown) => CountUnit | undefined);
  /** 主要参数：按输入（个别工具也看输出）取的动作、模式、名字或域名；取不到时按通用规则（搜索词、结果里对象的标题）。 */
  argument?: (input: unknown, output: unknown) => string | undefined;
  /** 成功后右侧的结果说明（改动类工具）；取不到时显示数量。 */
  result?: (input: unknown, output: unknown) => string | undefined;
  /** 这个工具会改动的数据：结束后让对应查询失效。有它就是改动类工具。 */
  changes?: ToolDataScope;
  /** 改动类工具但不用刷新查询（播放控制，分区事件会推到浏览器）。 */
  writes?: true;
};

const searchUnits: Readonly<Record<string, CountUnit>> = { albums: "albums", tracks: "tracks", artists: "artists" };
const favoriteUnits: Readonly<Record<string, CountUnit>> = { track: "tracks", tracks: "tracks", album: "albums", albums: "albums", artist: "artists", artists: "artists" };
const favoriteKinds: Readonly<Record<string, string>> = { get track() { return t().fkTrack; }, get tracks() { return t().fkTrack; }, get album() { return t().fkAlbum; }, get albums() { return t().fkAlbum; }, get artist() { return t().fkArtist; }, get artists() { return t().fkArtist; } };
const playbackActions: Readonly<Record<string, string>> = { get play() { return t().paPlay; }, get pause() { return t().paPause; }, get stop() { return t().paStop; }, get next() { return t().paNext; }, get previous() { return t().paPrevious; }, get seek() { return t().paSeek; } };
const placements: Readonly<Record<string, string>> = { get replace() { return t().plReplace; }, get next() { return t().plNext; }, get end() { return t().plEnd; } };
const queueActions: Readonly<Record<string, string>> = { get remove() { return t().qaRemove; }, get move() { return t().qaMove; }, get clear() { return t().qaClear; }, get play_entry() { return t().qaPlayEntry; } };
const playModes: Readonly<Record<string, string>> = { get sequential() { return t().pmSequential; }, get repeat_all() { return t().pmRepeatAll; }, get repeat_one() { return t().pmRepeatOne; }, get shuffle() { return t().pmShuffle; } };

/** 输入里某个枚举字段对应的中文。 */
const pick = (key: string, names: Readonly<Record<string, string>>) => (input: unknown) => names[stringField(input, key) ?? ""];

/** 输出里某个数字字段，写成“N 首”。 */
const trackNumberOf = (key: string) => (_input: unknown, output: unknown): string | undefined => {
  const count = isRecord(output) ? output[key] : undefined;
  return typeof count === "number" ? t().unitCount("tracks", count) : undefined;
};

/** 输出里 tracks 列表的长度，写成“N 首”。 */
function trackListOf(_input: unknown, output: unknown): string | undefined {
  const tracks = isRecord(output) ? output["tracks"] : undefined;
  return Array.isArray(tracks) ? t().unitCount("tracks", tracks.length) : undefined;
}

/** 输入里 ID 列表的长度，写成“N 首”。 */
function trackCountOf(input: unknown): string | undefined {
  const ids = isRecord(input) ? input["track_ids"] : undefined;
  return Array.isArray(ids) && ids.length > 0 ? t().unitCount("tracks", ids.length) : undefined;
}

function volumeOf(input: unknown): string | undefined {
  if (!isRecord(input)) return undefined;
  if (input["muted"] === true) return t().muted;
  const volume = input["volume"];
  if (typeof volume === "number" && volume >= 0 && volume <= 1) return t().volume(Math.round(volume * 100));
  return input["muted"] === false ? t().unmuted : undefined;
}

/** 收藏还是取消收藏：看输入的 favorited，没有时看结果的。 */
function favoritedOf(input: unknown, output: unknown): string | undefined {
  const favorited = isRecord(input) && typeof input["favorited"] === "boolean" ? input["favorited"] : isRecord(output) ? output["favorited"] : undefined;
  return favorited === true ? t().favorited : favorited === false ? t().unfavorited : undefined;
}

const done = (key: DoneKey) => () => t()[key];

/** 外部匹配认到的层级（match_release_external 的 level）。 */
const matchLevels: Readonly<Record<string, string>> = { get release() { return t().mlRelease; }, get release_group() { return t().mlReleaseGroup; }, get recording() { return t().mlRecording; } };

/** 修正专辑字段的字段名（与发行信息的编辑对话框一致）。 */
export const releaseFieldLabels: Readonly<Record<string, string>> = {
  get title() { return t().rfTitle; },
  get album_artist() { return t().rfAlbumArtist; },
  get year() { return t().rfYear; },
  get genre() { return t().rfGenre; },
  get label() { return t().rfLabel; },
  get catalog_number() { return t().rfCatalog; },
  get edition() { return t().rfEdition; },
  get barcode() { return t().rfBarcode; },
};

/** correct_track 改了哪些字段：“曲目标题、曲目艺人”（M7 I）。 */
function correctedTrackFieldsOf(input: unknown): string | undefined {
  const changes = isRecord(input) ? input["changes"] : undefined;
  if (!isRecord(changes)) return undefined;
  const names = Object.keys(changes).map((key) => (key === "title" ? t().trackTitle : key === "artist" ? t().trackArtist : key));
  return names.length === 0 ? undefined : names.join(t().listJoin);
}

/** correct_release 改了哪些字段：“标题、年份”。 */
function correctedFieldsOf(input: unknown): string | undefined {
  const changes = isRecord(input) ? input["changes"] : undefined;
  if (!isRecord(changes)) return undefined;
  const names = Object.keys(changes).map((key) => releaseFieldLabels[key] ?? key);
  return names.length === 0 ? undefined : names.join(t().listJoin);
}

const groupActions: Readonly<Record<string, string>> = { get join() { return t().gaJoin; }, get detach() { return t().gaDetach; } };
const reviewActions: Readonly<Record<string, string>> = { get review() { return t().raReview; }, get unreview() { return t().raUnreview; } };
const reviewResults: Readonly<Record<string, string>> = { get review() { return t().rrReview; }, get unreview() { return t().rrUnreview; } };

/** set_default_release：release_id 为 null 是改回自动选择。 */
function defaultReleaseOf(input: unknown): string | undefined {
  return isRecord(input) && input["release_id"] === null ? t().resetAuto : undefined;
}

/** rename_artist：mode=auto 是改回最常见的写法，否则是新名字。 */
function renameOf(input: unknown): string | undefined {
  return stringField(input, "mode") === "auto" ? t().resetCommonName : stringField(input, "name");
}

/** ignore_artist_candidate：ignored 为 false 是恢复提示。 */
function ignoredOf(input: unknown, phrases: readonly [string, string]): string | undefined {
  if (!isRecord(input) || typeof input["ignored"] !== "boolean") return undefined;
  return input["ignored"] ? phrases[0] : phrases[1];
}

/** 地址的域名（去掉开头的 www.）；不是 http、https 的地址是 null。只显示域名，不显示路径与查询串。 */
export function domainOf(url: string): string | null {
  try {
    const parsed = new URL(url);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
    return parsed.hostname.replace(/^www\./, "");
  } catch {
    return null;
  }
}

/** fetch_page 访问的域名：跳转到了别的域名时写“甲 → 乙”。 */
function fetchedDomainOf(input: unknown, output: unknown): string | undefined {
  const requested = domainOf(stringField(input, "url") ?? "");
  const final = domainOf(stringField(output, "final_url") ?? "");
  if (requested === null) return final ?? undefined;
  return final !== null && final !== requested ? `${requested} → ${final}` : requested;
}

function fetchedOf(_input: unknown, output: unknown): string | undefined {
  return isRecord(output) && output["truncated"] === true ? t().readTruncated : t().readDone;
}

/** 结果列表的条数：输出的 results，没有时 items。 */
function resultCountOf(output: unknown, unit: CountUnit): string | undefined {
  if (!isRecord(output)) return undefined;
  const list = Array.isArray(output["results"]) ? output["results"] : Array.isArray(output["items"]) ? output["items"] : null;
  return list === null ? undefined : t().unitCount(unit, list.length);
}

export function isMusicRead(name: string): boolean {
  return name === "search_music_metadata" || name === "get_music_metadata";
}

const musicEntities: Readonly<Record<string, string>> = { get artist() { return t().meArtist; }, get release() { return t().meRelease; }, get "release-group"() { return t().meReleaseGroup; }, get release_group() { return t().meReleaseGroup; }, get recording() { return t().meRecording; } };
const musicFields: Readonly<Record<string, string>> = {
  get "artist-credits"() { return t().mfCredits; }, get releases() { return t().mfReleases; }, get "release-groups"() { return t().mfReleaseGroups; }, get recordings() { return t().mfRecordings; },
  get labels() { return t().mfLabels; }, get "cover-art"() { return t().mfCoverArt; }, get media() { return t().mfMedia; }, get discids() { return t().mfDiscIds; }, get isrcs() { return t().mfIsrcs; }, get aliases() { return t().mfAliases; },
};

/** search_music_metadata：“专辑：查询词”。 */
function musicQueryOf(input: unknown): string | undefined {
  const query = stringField(input, "query");
  const entity = musicEntities[stringField(input, "entity") ?? ""];
  if (query === undefined) return entity;
  return entity === undefined ? query : t().entityQuery(entity, query);
}

/** 查到条目后显示名称，等待结果时用编号区分不同的请求。 */
function musicEntryOf(input: unknown, output: unknown): string | undefined {
  const entry = isRecord(output) && isRecord(output["metadata"]) ? output["metadata"] : output;
  const name = stringField(entry, "title") ?? stringField(entry, "name");
  const entity = musicEntities[stringField(input, "entity") ?? ""];
  const target = name ?? [entity, stringField(input, "mbid")].filter(Boolean).join(" ");
  const include = isRecord(input) ? input["include"] : undefined;
  const fields = Array.isArray(include) ? include.map((field: unknown) => typeof field === "string" ? musicFields[field] : undefined).filter(Boolean) : [];
  const offset = isRecord(input) ? input["offset"] : undefined;
  const page = typeof offset === "number" && offset > 0 ? t().fromItem(offset + 1) : undefined;
  return [target, fields.join(t().listJoin), page].filter(Boolean).join(" · ") || undefined;
}

const searchResultsOf = (_input: unknown, output: unknown) => resultCountOf(output, "results");

/** 通用写入接口的参数：方法加路径，例如“PUT /api/v1/admin/…”。 */
function apiRequestOf(input: unknown): string | undefined {
  const method = stringField(input, "method");
  const path = stringField(input, "path");
  return method && path ? `${method} ${path}` : undefined;
}

const toolLabels: Readonly<Record<string, ToolLabel>> = {
  // ---- 曲库（只读，C2）----
  search_library: { get label() { return t().tlSearchLibrary; }, icon: Search, unit: (input) => searchUnits[stringField(input, "type") ?? ""] },
  list_albums: { get label() { return t().tlListAlbums; }, icon: Disc3, unit: "albums" },
  get_album: { get label() { return t().tlGetAlbum; }, icon: FileText, unit: "releases" },
  get_release: { get label() { return t().tlGetRelease; }, icon: FileText, unit: "tracks" },
  get_track: { get label() { return t().tlGetTrack; }, icon: FileText },
  list_artists: { get label() { return t().tlListArtists; }, icon: MicVocal, unit: "artists" },
  get_artist: { get label() { return t().tlGetArtist; }, icon: MicVocal },
  list_artist_albums: { get label() { return t().tlListArtistAlbums; }, icon: Disc3, unit: "albums" },
  list_artist_tracks: { get label() { return t().tlListArtistTracks; }, icon: ListMusic, unit: "tracks" },
  get_release_evidence: { get label() { return t().tlGetReleaseEvidence; }, icon: FileSearch },
  list_release_issues: { get label() { return t().tlListReleaseIssues; }, icon: ClipboardCheck, unit: "releases" },
  get_release_issues: { get label() { return t().tlGetReleaseIssues; }, icon: ClipboardCheck },
  list_scans: { get label() { return t().tlListScans; }, icon: ScanLine, unit: "scans" },
  get_scan_report: { get label() { return t().tlGetScanReport; }, icon: ScanLine },
  get_scan_status: { get label() { return t().tlGetScanStatus; }, icon: Activity },
  list_operations: { get label() { return t().tlListOperations; }, icon: History, unit: "entries" },

  // ---- 选歌与歌单草稿（只读）：筛选写满足条件的总数，相似写返回的首数 ----
  list_sound_tags: { get label() { return t().tlListSoundTags; }, icon: Tags },
  find_tracks: { get label() { return t().tlFindTracks; }, icon: ListFilter, result: trackNumberOf("matched_count") },
  similar_tracks: { get label() { return t().tlSimilarTracks; }, icon: AudioWaveform, result: trackListOf },
  draft_playlist: { get label() { return t().tlDraftPlaylist; }, icon: ListMusic, argument: (input) => stringField(input, "title"), result: trackNumberOf("track_count") },

  // ---- 播放与队列（C5）：分区事件会推到浏览器，不用另外刷新 ----
  get_playback: { get label() { return t().tlGetPlayback; }, icon: Radio },
  get_queue: { get label() { return t().tlGetQueue; }, icon: ListOrdered, unit: "tracks" },
  control_playback: { get label() { return t().tlControlPlayback; }, icon: Play, argument: pick("action", playbackActions), writes: true },
  play_tracks: { get label() { return t().tlPlayTracks; }, icon: ListPlus, argument: pick("placement", placements), result: trackCountOf, writes: true },
  edit_queue: { get label() { return t().tlEditQueue; }, icon: ListOrdered, argument: pick("action", queueActions), writes: true },
  set_play_mode: { get label() { return t().tlSetPlayMode; }, icon: Repeat, argument: pick("mode", playModes), writes: true },
  transfer_playback: { get label() { return t().tlTransferPlayback; }, icon: Cast, writes: true },
  set_device_volume: { get label() { return t().tlSetDeviceVolume; }, icon: Volume2, argument: volumeOf, writes: true },

  // ---- 播放历史（C5）----
  list_play_history: { get label() { return t().tlListPlayHistory; }, icon: History, unit: "tracks" },
  list_recent_releases: { get label() { return t().tlListRecentReleases; }, icon: Disc3, unit: "albums" },
  delete_play_history_item: { get label() { return t().tlDeletePlayHistoryItem; }, icon: Trash2, result: done("doneDeleted"), changes: "history" },

  // ---- 收藏与歌单（C5）----
  list_favorites: {
    get label() { return t().tlListFavorites; },
    icon: Heart,
    unit: (input) => favoriteUnits[stringField(input, "kind") ?? ""],
    argument: pick("kind", favoriteKinds),
  },
  list_playlists: { get label() { return t().tlListPlaylists; }, icon: ListMusic, unit: "playlists" },
  get_playlist: { get label() { return t().tlGetPlaylist; }, icon: ListMusic, unit: "tracks" },
  set_favorite: { get label() { return t().tlSetFavorite; }, icon: Heart, argument: pick("kind", favoriteKinds), result: favoritedOf, changes: "favorites" },
  create_playlist: { get label() { return t().tlCreatePlaylist; }, icon: ListPlus, argument: (input) => stringField(input, "name"), result: done("doneCreated"), changes: "playlists" },
  rename_playlist: { get label() { return t().tlRenamePlaylist; }, icon: Pencil, argument: (input) => stringField(input, "name"), result: done("doneRenamed"), changes: "playlists" },
  delete_playlist: { get label() { return t().tlDeletePlaylist; }, icon: Trash2, result: done("doneDeleted"), changes: "playlists" },
  add_playlist_tracks: { get label() { return t().tlAddPlaylistTracks; }, icon: ListPlus, result: trackCountOf, changes: "playlists" },
  remove_playlist_track: { get label() { return t().tlRemovePlaylistTrack; }, icon: ListMinus, result: done("doneRemoved"), changes: "playlists" },
  move_playlist_track: { get label() { return t().tlMovePlaylistTrack; }, icon: ArrowUpDown, result: done("doneMoved"), changes: "playlists" },

  // ---- 曲库与艺人的治理（C6，管理员）：assistant 模式下先合成方案给用户确认 ----
  correct_release: { get label() { return t().tlCorrectRelease; }, icon: PenLine, argument: correctedFieldsOf, result: done("doneChanged"), changes: "catalog" },
  correct_track: { get label() { return t().tlCorrectTrack; }, icon: PenLine, argument: correctedTrackFieldsOf, result: done("doneChanged"), changes: "catalog" },
  change_release_group: { get label() { return t().tlChangeReleaseGroup; }, icon: Layers, argument: pick("action", groupActions), result: done("doneAdjusted"), changes: "catalog" },
  set_default_release: { get label() { return t().tlSetDefaultRelease; }, icon: Pin, argument: defaultReleaseOf, result: done("doneSet"), changes: "catalog" },
  review_release_issue: {
    get label() { return t().tlReviewReleaseIssue; },
    icon: ClipboardCheck,
    argument: pick("action", reviewActions),
    result: (input) => reviewResults[stringField(input, "action") ?? ""] ?? t().doneCompleted,
    changes: "catalog",
  },
  preview_release_claim: { get label() { return t().tlPreviewReleaseClaim; }, icon: FileSearch },
  claim_release: { get label() { return t().tlClaimRelease; }, icon: FileInput, result: done("doneClaimed"), changes: "catalog" },
  preview_release_merge: { get label() { return t().tlPreviewReleaseMerge; }, icon: FileSearch },
  merge_releases: { get label() { return t().tlMergeReleases; }, icon: Merge, result: done("doneMerged"), changes: "catalog" },
  merge_artists: { get label() { return t().tlMergeArtists; }, icon: Merge, result: done("doneMerged"), changes: "artists" },
  preview_artist_split: { get label() { return t().tlPreviewArtistSplit; }, icon: FileSearch },
  split_artist: { get label() { return t().tlSplitArtist; }, icon: Split, result: done("doneSplit"), changes: "artists" },
  rename_artist: { get label() { return t().tlRenameArtist; }, icon: Pencil, argument: renameOf, result: done("doneRenamed"), changes: "artists" },
  ignore_artist_candidate: {
    get label() { return t().tlIgnoreArtistCandidate; },
    icon: EyeOff,
    argument: (input) => ignoredOf(input, [t().ignIgnore, t().ignRestore]),
    result: (input) => ignoredOf(input, [t().ignIgnored, t().ignRestored]),
    changes: "artists",
  },
  revert_operation: { get label() { return t().tlRevertOperation; }, icon: Undo2, result: done("doneUndone"), changes: "catalog" },

  // ---- 单张专辑整理（管理员）：读音乐目录里的文件，经程序核对后建立对应、重新归组 ----
  list_library_directory: { get label() { return t().tlListLibraryDirectory; }, icon: FolderOpen, argument: (input) => stringField(input, "path") || undefined, unit: "items" },
  read_library_file: { get label() { return t().tlReadLibraryFile; }, icon: FileText, argument: (input) => stringField(input, "path") },
  load_skill: { get label() { return t().tlLoadSkill; }, icon: BookOpen, argument: (input) => stringField(input, "name") },
  match_release_external: {
    get label() { return t().tlMatchReleaseExternal; },
    icon: Link2,
    result: (_input, output) => t().matchedTo(matchLevels[stringField(output, "level") ?? ""] ?? ""),
    changes: "catalog",
  },
  regroup_local_files: { get label() { return t().tlRegroupLocalFiles; }, icon: FolderTree, result: done("doneSubmitted"), changes: "catalog" },

  // ---- 联网（C8，只读）：外部内容带来源标记进入模型 ----
  web_search: { get label() { return t().tlWebSearch; }, icon: Globe, result: searchResultsOf },
  [NATIVE_SEARCH]: { get label() { return t().tlNativeSearch; }, icon: Globe, result: searchResultsOf },
  fetch_page: { get label() { return t().tlFetchPage; }, icon: Newspaper, argument: fetchedDomainOf, result: fetchedOf },
  search_music_metadata: { get label() { return t().tlSearchMusicMetadata; }, icon: Library, argument: musicQueryOf, result: (_input, output) => resultCountOf(output, "hits") },
  get_music_metadata: { get label() { return t().tlGetMusicMetadata; }, icon: BookOpen, argument: musicEntryOf },
  get_system_status: { get label() { return t().tlGetSystemStatus; }, icon: Activity },
  get_disk_usage: { get label() { return t().tlGetDiskUsage; }, icon: Activity },
  list_recent_logs: { get label() { return t().tlListRecentLogs; }, icon: FileText, unit: "entries" },
  query_database: { get label() { return t().tlQueryDatabase; }, icon: Database },
  get_runtime_snapshot: { get label() { return t().tlGetRuntimeSnapshot; }, icon: Cpu },
  list_files: { get label() { return t().tlListFiles; }, icon: FolderOpen, argument: (input) => stringField(input, "path") },
  read_file: { get label() { return t().tlReadFile; }, icon: FileText, argument: (input) => stringField(input, "path") },
  search_files: { get label() { return t().tlSearchFiles; }, icon: FileSearch, argument: (input) => stringField(input, "pattern") },
  list_api_routes: { get label() { return t().tlListApiRoutes; }, icon: Search, argument: (input) => stringField(input, "query") },
  api_get: { get label() { return t().tlApiGet; }, icon: Server, argument: (input) => stringField(input, "path") },
  api_request: { get label() { return t().tlApiRequest; }, icon: Wrench, argument: apiRequestOf, writes: true },
  get_runtime_environment: { get label() { return t().tlGetRuntimeEnvironment; }, icon: Server },
  search_project_issues: { get label() { return t().tlSearchProjectIssues; }, icon: Search, argument: (input) => stringField(input, "query") },
  // 报告卡片单独渲染，过程里只记一行。
  file_issue_report: { get label() { return t().tlFileIssueReport; }, icon: Bug, argument: (input) => stringField(input, "title") },
  get_backup_overview: { get label() { return t().tlGetBackupOverview; }, icon: FileSearch },
  start_backup: { get label() { return t().tlStartBackup; }, icon: Wrench, result: done("doneStarted"), writes: true },
  set_backup_retention: { get label() { return t().tlSetBackupRetention; }, icon: Wrench, result: done("doneSaved"), writes: true },
  list_library_roots: { get label() { return t().tlListLibraryRoots; }, icon: Library },
  get_scan_schedule: { get label() { return t().tlGetScanSchedule; }, icon: ScanLine },
  // add_library_root、add_root_exclusion 已从管家工具里删除（改用需确认的接口工具），名称留着显示旧对话里的调用。
  add_library_root: { get label() { return t().tlAddLibraryRoot; }, icon: Library, result: done("doneAdded"), writes: true },
  set_library_root_enabled: { get label() { return t().tlSetLibraryRootEnabled; }, icon: Library, result: done("doneChanged"), writes: true },
  add_root_exclusion: { get label() { return t().tlAddRootExclusion; }, icon: EyeOff, result: done("doneAdded"), writes: true },
  remove_root_exclusion: { get label() { return t().tlRemoveRootExclusion; }, icon: EyeOff, result: done("doneRemoved"), writes: true },
  start_scan: { get label() { return t().tlStartScan; }, icon: ScanLine, result: done("doneLaunched"), writes: true },
  cancel_scan: { get label() { return t().tlCancelScan; }, icon: ScanLine, result: done("doneCanceled"), writes: true },
  set_scan_schedule: { get label() { return t().tlSetScanSchedule; }, icon: ScanLine, result: done("doneSaved"), writes: true },
  list_members: { get label() { return t().tlListMembers; }, icon: FileSearch, unit: "members" },
  set_member_disabled: { get label() { return t().tlSetMemberDisabled; }, icon: Wrench, result: done("doneChanged"), writes: true },
  revoke_member_sessions: { get label() { return t().tlRevokeMemberSessions; }, icon: Wrench, result: done("doneRevoked"), writes: true },
  get_track_audio: { get label() { return t().tlGetTrackAudio; }, icon: Activity },
  get_analysis_progress: { get label() { return t().tlGetAnalysisProgress; }, icon: Activity },
  get_zone_settings: { get label() { return t().tlGetZoneSettings; }, icon: Volume2 },
  set_zone_settings: { get label() { return t().tlSetZoneSettings; }, icon: Volume2, result: done("doneChanged"), writes: true },
  list_peq_presets: { get label() { return t().tlListPeqPresets; }, icon: Volume2, unit: "presets" },
  apply_peq_preset: { get label() { return t().tlApplyPeqPreset; }, icon: Volume2, result: done("doneApplied"), writes: true },

  // ---- 向用户提问：选项卡片单独渲染，过程里只记一行 ----
  ask_user: { get label() { return t().tlAskUser; }, icon: MessageCircleQuestion, argument: (input) => stringField(input, "question") },

  // ---- 记忆（C10，只作用于本人）：主要参数是记下的内容 ----
  remember: {
    get label() { return t().tlRemember; },
    icon: BookmarkPlus,
    argument: (input) => stringField(input, "content"),
    result: (input) => (stringField(input, "id") === undefined ? t().doneNoted : t().doneRewritten),
    changes: "memories",
  },
  forget: { get label() { return t().tlForget; }, icon: BookmarkMinus, result: done("doneDeleted"), changes: "memories" },
  list_memories: { get label() { return t().tlListMemories; }, icon: Bookmark, unit: "memories" },
};

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function stringField(value: unknown, key: string): string | undefined {
  if (!isRecord(value)) return undefined;
  const field = value[key];
  return typeof field === "string" && field.trim() !== "" ? field : undefined;
}

// 接口工具方案项的图标键（后端 apitools 的 Icon，与任务设计文档的键表一致）。
const planIcons: Readonly<Record<string, LucideIcon>> = {
  dismiss: Ban,
  select: CircleCheck,
  revert: Undo2,
  retry: RotateCcw,
  requery: RefreshCw,
  adopt: PenLine,
  toggle: Power,
  key: KeyRound,
  key_clear: KeyRound,
  start: Play,
  stop: Square,
  edit: Pencil,
  link: Link2,
  reject: ThumbsDown,
  accept: ThumbsUp,
  merge: Merge,
  split: Split,
  add: Plus,
  remove: Minus,
  delete: Trash2,
  rename: PenLine,
  ignore: EyeOff,
  claim: FileInput,
  review: ClipboardCheck,
  group: Layers,
  default: Star,
  folder: FolderOpen,
  move: FolderInput,
  schedule: Clock,
  scan: ScanLine,
  cancel: CircleX,
  user: User,
  password: Lock,
  logout: LogOut,
  backup: Archive,
  network: Globe,
  test: Activity,
  device: Cast,
  pair: Link,
  plugin: Puzzle,
  settings: Settings,
};

/** 方案项的图标：后端给了图标键时按键取，不认识的键用扳手；没给（专用工具、旧方案）时是 null。 */
export function planIconOf(key: string | undefined): LucideIcon | null {
  if (key === undefined || key === "") return null;
  return planIcons[key] ?? Wrench;
}

type PlanParam = NonNullable<PlanItemDTO["params"]>[number];

/**
 * 方案卡里一项的显示：名称、图标、改动与参数。图标取后端给的图标键，专用工具用登记的图标。
 * 外部匹配把层级写进名称（匹配到 MusicBrainz 发行组），外部名称与编号是参数，不画“（空）→”。
 */
export function planItemViewOf(item: PlanItemDTO): { label: string; icon: LucideIcon | null; changes: PlanItemDTO["changes"]; params: readonly PlanParam[] } {
  const known = toolLabels[item.tool];
  const icon = planIconOf(item.icon) ?? known?.icon ?? null;
  const label = toolLabelOf(item.tool, item.label).label;
  const params = item.params ?? [];
  if (item.tool !== "match_release_external") return { label, icon, changes: item.changes, params };
  const after = (field: string) => item.changes.find((change) => change.field === field)?.after;
  const level = matchLevels[typeof after("level") === "string" ? (after("level") as string) : ""];
  const name = after("musicbrainz");
  const id = after("matched_mbid");
  const own = new Set(["musicbrainz", "matched_mbid", "level"]);
  return {
    label: level === undefined ? label : t().labelWithLevel(label, level),
    icon,
    changes: item.changes.filter((change) => !own.has(change.field)),
    params: [
      ...(isRecord(name) && typeof name["title"] === "string" ? [{ label: t().levelName(level), value: name["title"] }] : []),
      ...(typeof id === "string" && id !== "" ? [{ label: t().mbId, value: id }] : []),
      ...params,
    ],
  };
}

/** 工具的名称与图标；未登记的工具名原样显示。 */
export function toolLabelOf(name: string, label?: string): { label: string; icon: LucideIcon } {
  const known = toolLabels[name];
  if (known !== undefined) return { label: known.label, icon: known.icon };
  // 接口工具没有在这里登记：用后端下发的中文用途，没有时退回工具名。
  return { label: label ?? name, icon: Wrench };
}

/**
 * 主要参数：工具自己的规则（动作、模式、歌单名）优先；否则是输入里的搜索词，或结果里对象的标题
 * （专辑、版本、曲目、艺人、歌单）；都没有时是 null。
 */
export function toolArgumentOf(name: string, input: unknown, output: unknown): string | null {
  const own = toolLabels[name]?.argument?.(input, output);
  if (own !== undefined) return own;
  const query = stringField(input, "q");
  if (query !== undefined) return query;
  if (!isRecord(output)) return null;
  return (
    stringField(output, "title") ??
    stringField(output, "name") ??
    stringField(output["representative"], "title") ??
    stringField(output["artist"], "name") ??
    stringField(output["playlist"], "name") ??
    stringField(output["track"], "title") ??
    null
  );
}

/** 搜索结果里的来源（web_search 与模型自带搜索）：标题与地址；标题可能为空，没有可用地址的项不列。 */
export function toolSourcesOf(name: string, output: unknown, input?: unknown): { title: string; url: string }[] {
  if (isMusicRead(name) && isRecord(output) && output["retried"] === true) {
    const kind = stringField(input, "entity");
    if (kind === undefined || !Object.hasOwn(musicEntities, kind)) return [];
    let entity = kind === "release_group" ? "release-group" : kind;
    const metadata = output["metadata"];
    let entries = name === "get_music_metadata" ? [metadata] : output["results"];
    if (entity === "release-group" && isRecord(metadata) && Array.isArray(metadata["releases"])) {
      entity = "release";
      entries = metadata["releases"];
    }
    if (!Array.isArray(entries)) return [];
    const links = [];
    for (const entry of entries) {
      const id = stringField(entry, "mbid");
      if (!isUuid(id)) continue;
      const parts = [stringField(entry, "title") ?? stringField(entry, "name") ?? id, stringField(entry, "date"), stringField(entry, "country")];
      if (entity === "release" && isRecord(entry)) {
        const media = Array.isArray(entry["media"]) ? entry["media"] : [];
        for (const disc of media) {
          const count = isRecord(disc) ? disc["track_count"] : undefined;
          const detail = [stringField(disc, "format"), typeof count === "number" && t().unitCount("tracks", count)].filter(Boolean).join(" ");
          if (detail) parts.push(detail);
        }
        if (media.length === 0 && typeof entry["track_count"] === "number") parts.push(t().unitCount("tracks", entry["track_count"]));
        const barcode = stringField(entry, "barcode");
        if (barcode) parts.push(t().barcodeOf(barcode));
      }
      const title = parts.filter(Boolean).join(" · ");
      links.push({ title, url: `https://musicbrainz.org/${entity}/${id}` });
    }
    return links;
  }
  if ((name !== "web_search" && name !== NATIVE_SEARCH) || !isRecord(output) || !Array.isArray(output["results"])) return [];
  const sources: { title: string; url: string }[] = [];
  for (const result of output["results"] as unknown[]) {
    const url = stringField(result, "url");
    if (url !== undefined) sources.push({ url, title: stringField(result, "title") ?? "" });
  }
  return sources;
}

/** 结果数量：输出的 pagination.total（`total_relation` 为 gte 时只是下界，写成“1,000+”），没有分页时取 items 的长度；都没有、或工具没有单位时是 null。 */
export function toolCountOf(name: string, input: unknown, output: unknown): string | null {
  const known = toolLabels[name];
  const unit = typeof known?.unit === "function" ? known.unit(input) : known?.unit;
  if (unit === undefined || !isRecord(output)) return null;
  const pagination = output["pagination"];
  const total = isRecord(pagination) ? pagination["total"] : undefined;
  const items = output["items"];
  const count = typeof total === "number" ? total : Array.isArray(items) ? items.length : null;
  const atLeast = typeof total === "number" && isRecord(pagination) && pagination["total_relation"] === "gte";
  return count === null ? null : t().unitCount(unit, count, atLeast);
}

/** 成功的工具调用右侧的说明：改动类工具的结果（“已收藏”“3 首”），其余是数量；都没有时是 null。 */
export function toolResultOf(name: string, input: unknown, output: unknown): string | null {
  const result = toolLabels[name]?.result?.(input, output) ?? toolCountOf(name, input, output);
  if (!isMusicRead(name) || !isRecord(output)) return result;
  const fetched = stringField(output, "fetched_at");
  const saved = output["from_cache"] === true && fetched !== undefined ? t().savedOn(formatDate(fetched)) : null;
  const retry = output["retried"] === true ? t().retryDone : null;
  return [retry, result, saved].filter(Boolean).join(" · ") || null;
}

/** 读文件读到的图片（文件夹图片或音频内嵌封面）：缩略图接口所需的根与根内路径；没有图片时是 null。 */
export function toolImageOf(name: string, output: unknown): { rootId: string; path: string; embedded: boolean } | null {
  if (name !== "read_library_file" || !isRecord(output)) return null;
  const image = output["image"];
  if (!isRecord(image)) return null;
  const rootId = image["root_id"];
  const path = image["path"];
  if (typeof rootId !== "string" || rootId === "" || typeof path !== "string" || path === "") return null;
  return { rootId, path, embedded: image["source"] === "embedded" };
}

/** 改动类工具（播放控制、收藏、歌单与历史的写入、曲库与艺人的治理）；只读工具与未登记的工具不算。 */
export function toolWritesOf(name: string): boolean {
  const known = toolLabels[name];
  return known?.writes === true || known?.changes !== undefined;
}

/** 这个工具会改动哪类数据；只读与播放类工具是 null。 */
export function toolDataScopeOf(name: string): ToolDataScope | null {
  return toolLabels[name]?.changes ?? null;
}

const unfinishedMusicRead = () => t().unfinishedMusicRead;
const failurePhrases: Readonly<Record<string, string>> = {
  get not_found() { return t().failNotFound; },
  get permission_denied() { return t().failPermissionDenied; },
  get cancelled() { return t().failCancelled; },
  get interrupted() { return t().failInterrupted; },
  // 确认时填写的密钥、密码只在内存里，确认后服务重启就丢了（接口工具）。
  get user_values_expired() { return t().failUserValuesExpired; },
  // 该步触发了 token 上限，调用没有执行（合同第 7 节）。
  get token_limit() { return t().failTokenLimit; },
  get zone_offline() { return t().failZoneOffline; },
  get renderer_unavailable() { return t().failRendererUnavailable; },
  // 目标在读取之后被改过（版本号对不上），需要重新读取。
  get revision_conflict() { return t().failRevisionConflict; },
  // C6：方案里用户没有勾选的项；用户发了新消息、方案作废时没有执行的项。
  get declined_by_user() { return t().failDeclinedByUser; },
  get not_executed() { return t().failNotExecuted; },
  // C7：被审查拒绝的项；审查不可用时没有执行的项。
  get rejected_by_review() { return t().failRejectedByReview; },
  get review_unavailable() { return t().failReviewUnavailable; },
  // M7 D：自动整理里审查转人工的项（记为例外，等管理员处理）；一步里提出的修改超过 20 项。
  get escalated_to_human() { return t().failEscalatedToHuman; },
  get too_many_proposals() { return t().failTooManyProposals; },
  get queue_full() { return t().failQueueFull; },
  get volume_fixed() { return t().failVolumeFixed; },
  get playlist_limit_reached() { return t().failPlaylistLimitReached; },
  get playlist_track_limit_reached() { return t().failPlaylistTrackLimitReached; },
  get no_playable_tracks() { return t().failNoPlayableTracks; },
  // C8：联网搜索、读取网页与音乐资料库。
  get search_not_configured() { return t().failSearchNotConfigured; },
  get searxng_json_disabled() { return t().failSearxngJsonDisabled; },
  get search_key_invalid() { return t().failSearchKeyInvalid; },
  get search_quota_exceeded() { return t().failSearchQuotaExceeded; },
  get search_unreachable() { return t().failSearchUnreachable; },
  get egress_denied() { return t().failEgressDenied; },
  get fetch_blocked_address() { return t().failFetchBlockedAddress; },
  get fetch_blocked_port() { return t().failFetchBlockedPort; },
  get fetch_unsupported_type() { return t().failFetchUnsupportedType; },
  get fetch_too_many_redirects() { return t().failFetchTooManyRedirects; },
  get fetch_timeout() { return t().failFetchTimeout; },
  get fetch_not_found() { return t().failFetchNotFound; },
  get fetch_forbidden() { return t().failFetchForbidden; },
  get fetch_failed() { return t().failFetchFailed; },
  get rate_limited() { return t().failRateLimited; },
  get source_unavailable() { return t().failSourceUnavailable; },
  get source_incomplete() { return t().failSourceIncomplete; },
  get musicbrainz_retry_pending() { return unfinishedMusicRead(); },
  get musicbrainz_retry_failed() { return unfinishedMusicRead(); },
};

/** 失败的工具调用右侧的短语。 */
export function toolFailureOf(errorCode: string | null, name?: string): string {
  if (errorCode === "source_unavailable" && name !== undefined && isMusicRead(name)) return unfinishedMusicRead();
  return (errorCode === null ? undefined : failurePhrases[errorCode]) ?? t().failed;
}
