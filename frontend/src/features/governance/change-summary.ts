import type { FieldJSON } from "../catalog/api/decoders";
import type { ClaimSummaryDTO, DefaultVersionDTO, OperationChangesDTO, OperationItemDTO, OperationOriginDTO } from "./api/decoders";
import { displayValue, releaseFieldLabel, reviewIssueLabel, trackFieldLabel } from "./labels";
import { messagesFor } from "../../shared/i18n";
import { governanceMessages } from "./messages";

/**
 * 操作的来源标签：审查批准后自动执行的写“管家（审查通过）”（C7），管家确认方案后执行的写“管家（确认）”，管家直接执行的写“管家（直接执行）”，
 * MCP 令牌写“MCP”；后台自动整理写“自动整理 · 来源标识”（标识缺失时只写“自动整理”）；没有来源（页面上的操作）是 null。
 * 审查转给用户、由用户确认执行的项仍是“管家（确认）”。
 */
export function operationOriginLabel(origin: OperationOriginDTO | null | undefined): string | null {
  const m = messagesFor(governanceMessages);
  if (origin === null || origin === undefined || origin.source === "web") return null;
  if (origin.source === "mcp") return "MCP";
  if (origin.source === "other") return m.originOther;
  if (origin.source === "curation") return origin.provider === null || origin.provider === undefined || origin.provider === "" ? m.curation : m.curationFrom(sourceName(origin.provider));
  const reviewed = origin.review_id !== null && origin.review_id !== undefined && (origin.review_decision ?? "approved") === "approved";
  if (reviewed) return m.stewardReviewed;
  return origin.plan_id === null || origin.plan_id === undefined ? m.stewardDirect : m.stewardConfirmed;
}

// 外部源的显示名：已知的内置源写名字，其他的写标识本身（标识来自后端的声明，不是用户输入）。
const sourceNames: Record<string, string> = {
  get local_tracks() { return messagesFor(governanceMessages).srcLocalTracks; },
  musicbrainz: "MusicBrainz",
  coverartarchive: "Cover Art Archive",
  lrclib: "LRCLIB",
  wikidata: "Wikidata",
  commons: "Wikimedia Commons",
  get wikipedia() { return messagesFor(governanceMessages).srcWikipedia; },
  fanarttv: "Fanart.tv",
  theaudiodb: "TheAudioDB",
  acoustid: "AcoustID",
  get web_search() { return messagesFor(governanceMessages).srcWebSearch; },
  // 模型依据库内写法写入的修改（整理链 E），不是外部源，但按同样的方式筛选与撤销。
  get library_evidence() { return messagesFor(governanceMessages).srcLibraryEvidence; },
};

/**
 * 页面上显示的是不是自动值（外部资料或模型）：没有人工修正、有自动值，且当前显示的值与扫描值不同。
 * 层序是 人工 > 模型 > 扫描 > 外部，外部值只在本地没有值时显示，所以有自动值不等于显示的是它。
 */
export function autoValueShown(field: { correction: unknown; auto: unknown; scan_value: unknown; effective_value: unknown }): boolean {
  return field.correction === null && field.auto !== null && JSON.stringify(field.effective_value) !== JSON.stringify(field.scan_value);
}

/** 外部源的显示名。 */
export function sourceName(source: string): string {
  // 插件来源（plugin:<id>）在拿不到显示名的地方写插件标识。
  return sourceNames[source] ?? (source.startsWith("plugin:") ? source.slice("plugin:".length) : source);
}

type ChangeKind = OperationChangesDTO["kind"];

/** 撤销记录的名称，按它撤销的改动写；新增一种改动时必须在这里补上。拆分艺人与撤回单张专辑的模型修正不能再撤销，只写“撤销”。 */
const revertNames = {
  release_correction: "rvCorrection",
  release_auto_correction: "rvAuto",
  track_correction: "rvTrack",
  track_auto_correction: "rvTrackAuto",
  release_auto_invalidation: "rvInvalidation",
  track_auto_invalidation: "rvTrackInvalidation",
  release_external_artwork: "rvArtwork",
  track_external_lyrics: "rvLyrics",
  artist_external_artwork: "rvArtistArtwork",
  artist_external_bio: "rvArtistBio",
  artist_manual_image: "rvArtistImage",
  artist_manual_bio: "rvArtistBioEdit",
  artist_link: "rvArtistLink",
  release_external_description: "rvAlbumDescription",
  release_manual_description: "rvDescriptionEdit",
  external_link: "rvExternalLink",
  release_group_change: "rvGroup",
  release_group_default: "rvDefault",
  release_issue_review: "rvReview",
  release_claim: "rvClaim",
  release_merge: "rvMerge",
  release_auto_merge: "rvMerge",
  local_model_grouping: "rvModelGrouping",
  artist_merge: "rvArtistMerge",
  artist_split: "rvGeneric",
  artist_rename: "rvRename",
  artist_alias_add: "rvAliasAdd",
  artist_alias_remove: "rvAliasRemove",
  artist_candidate_ignore: "rvIgnoreHint",
  model_correction: "rvModelCorrection",
  model_correction_withdrawal: "rvGeneric",
  curation_match_dismissal: "rvDismissal",
  verification_decision: "rvVerification",
} as const satisfies Record<ChangeKind, string>;

function revertLabel(changes: OperationChangesDTO | null): string {
  const m = messagesFor(governanceMessages);
  if (changes === null) return m.rvGeneric;
  if (changes.kind === "artist_candidate_ignore" && !changes.ignored) return m.rvRestoreHint;
  return m[revertNames[changes.kind]];
}

/** 记录自己的类型：修正、归组、默认版本、核对与认领按它改的东西命名；撤销记录写“撤销”，并说明撤销的是哪一类（读不出改动时只写“撤销”）；不认识的类型写“其他操作”。 */
export function operationTypeLabel(item: Pick<OperationItemDTO, "type" | "changes">): string {
  const m = messagesFor(governanceMessages);
  switch (item.type) {
    case "release_correction":
      return m.opReleaseCorrection;
    case "release_group_change":
      return m.opGroupChange;
    case "release_group_default":
      return m.opDefault;
    case "release_issue_review":
      return m.opReview;
    case "release_claim":
      return m.opClaim;
    case "release_merge":
      return m.opMerge;
    case "release_auto_merge":
      return m.opAutoMerge;
    case "local_model_grouping":
      return m.opModelGrouping;
    case "release_auto_correction":
      return item.changes?.kind === "release_auto_invalidation" ? m.opAutoInvalidation : m.opAutoRelease;
    case "track_correction":
      return m.opTrackCorrection;
    case "track_auto_correction":
      return item.changes?.kind === "track_auto_invalidation" ? m.opTrackAutoInvalidation : m.opTrackAuto;
    case "release_external_artwork":
      return m.opArtwork;
    case "track_external_lyrics":
      return m.opLyrics;
    case "artist_external_artwork":
      return m.opArtistArtwork;
    case "artist_external_bio":
      return m.opArtistBio;
    case "artist_manual_image":
      return item.changes?.kind === "artist_manual_image" && item.changes.to === null ? m.opArtistImageDelete : m.opArtistImageSet;
    case "artist_manual_bio":
      return item.changes?.kind === "artist_manual_bio" && item.changes.to === null ? m.opArtistBioDelete : m.opArtistBioEdit;
    case "artist_link":
      return m.opArtistLink;
    case "release_external_description":
      return m.opAlbumDescription;
    case "release_manual_description":
      return item.changes?.kind === "release_manual_description" && item.changes.after === null ? m.opDescriptionRemove : m.opDescriptionEdit;
    case "external_link":
      return m.opExternalLink;
    case "artist_merge":
      return m.opArtistMerge;
    case "artist_split":
      return m.opArtistSplit;
    case "artist_rename":
      return m.opArtistRename;
    case "artist_alias_add":
      return m.opAliasAdd;
    case "artist_alias_remove":
      return m.opAliasRemove;
    case "artist_candidate_ignore":
      return item.changes?.kind === "artist_candidate_ignore" && !item.changes.ignored ? m.opRestoreDuplicateHint : m.opIgnoreDuplicateHint;
    case "model_correction":
      return m.opModelCorrection;
    case "model_correction_withdrawal":
      return m.opModelWithdrawal;
    case "curation_match_dismissal":
      return m.opDismissal;
    case "verification_decision":
      return item.changes?.kind === "verification_decision" && item.changes.verdict === "keep" ? m.opKeepCredit : m.opNotSame;
    case "revert":
      return revertLabel(item.changes);
    case "other":
      return m.opOther;
  }
}

/** 默认版本的显示：没有指定是“自动选择”；指定的版本写《标题》，年份与版本说明有才写，如“《Sample》（2015 · Remaster）”。 */
export function defaultVersionText(version: DefaultVersionDTO | null): string {
  const m = messagesFor(governanceMessages);
  if (version === null) return m.autoSelect;
  const detail = [version.year === null ? null : String(version.year), version.edition].filter((part) => part !== null).join(" · ");
  return detail === "" ? m.work(version.title) : m.workWithDetail(version.title, detail);
}

/** 认领迁移了（或保留了）哪几类：修正写字段名，专辑、默认版本与核对写类别，如“修正 标题、流派；专辑；默认版本；核对 来源类型”。没有内容时是 null。 */
function claimPartsText(summary: ClaimSummaryDTO): string | null {
  const m = messagesFor(governanceMessages);
  const parts = [
    summary.corrections.length === 0 ? null : m.claimCorrections(summary.corrections.map((field) => releaseFieldLabel(field)).join(m.listJoin)),
    summary.track_corrections === undefined ? null : m.claimTrackCorrections(summary.track_corrections),
    summary.album ? m.claimAlbum : null,
    summary.defaults === 0 ? null : summary.defaults === 1 ? m.claimDefault : m.claimDefaults(summary.defaults),
    summary.links === undefined ? null : m.claimLinks(summary.links),
    summary.suppressions === undefined ? null : m.claimSuppressions(summary.suppressions),
    summary.match_dismissals === undefined ? null : m.claimDismissals(summary.match_dismissals),
    summary.reviews.length === 0 ? null : m.claimReviews(summary.reviews.map((issue) => reviewIssueLabel(issue)).join(m.listJoin)),
  ].filter((part) => part !== null);
  return parts.length === 0 ? null : parts.join(m.itemJoin);
}

/**
 * 改动逐条一行。字段修正写“字段：前 → 后”（取当时的有效值），恢复扫描值与留空另加说明；归组写专辑的移动（标题是当时用户看到的专辑名）；
 * 默认版本写“默认版本：自动选择 → 《标题》（年份 · 版本说明）”（版本取当时的快照）；核对写“归组冲突：标记为已核对”或“…：取消核对”，
 * 缺失曲目带上核对时的曲目数，如“缺失曲目（3 首）：标记为已核对”。
 * reverse 为 true 时前后互换，写出“撤销之后会变成什么”：撤销前的预览用它，读起来是“改回去”。
 * 改动内容不可读（记录里的状态损坏）时只说明这一点，不让列表失败。
 */
/** 一次艺人治理影响的范围：“1 个名字、12 个版本、150 首曲目”，为 0 的不写。 */
function artistScopeText(scope: { name_count: number; release_count: number; track_count: number }): string {
  const m = messagesFor(governanceMessages);
  return [
    scope.name_count === 0 ? null : m.scopeNames(scope.name_count),
    scope.release_count === 0 ? null : m.scopeReleases(scope.release_count),
    scope.track_count === 0 ? null : m.scopeTracks(scope.track_count),
  ]
    .filter((part) => part !== null)
    .join(m.listJoin);
}

/** 自动层的一个值：没有自动值写“无”，明确留空写“留空”，其余写值本身。 */
type HistoryIntent = { mode: "set" | "null"; value?: FieldJSON | undefined };

function autoText(auto: HistoryIntent | null, field: string): string {
  const m = messagesFor(governanceMessages);
  if (auto === null) return m.none;
  return auto.mode === "null" || auto.value === undefined ? m.leftBlank : displayValue(auto.value, field);
}

/** 曲目的自动值：没有写“（无）”（与曲目记录原来的写法一致）。 */
function trackAutoText(auto: HistoryIntent | null, field: string): string {
  const m = messagesFor(governanceMessages);
  if (auto === null) return m.noneParen;
  return auto.mode === "null" || auto.value === undefined ? m.leftBlank : displayValue(auto.value, field);
}

// 匹配依据的名称；不认识的依据写标识本身。
const linkMethodLabels: Readonly<Record<string, string>> = {
  get tag_id() { return messagesFor(governanceMessages).linkTagId; },
  get barcode() { return messagesFor(governanceMessages).linkBarcode; },
  get catalog_number() { return messagesFor(governanceMessages).linkCatalog; },
  isrc: "ISRC",
  get disc_id() { return messagesFor(governanceMessages).linkDiscId; },
  get acoustid() { return messagesFor(governanceMessages).linkAcoustid; },
  get search() { return messagesFor(governanceMessages).linkSearch; },
  get model() { return messagesFor(governanceMessages).linkModel; },
  get album_structure() { return messagesFor(governanceMessages).linkAlbumStructure; },
  get independent_review() { return messagesFor(governanceMessages).linkReview; },
  get artist_credit() { return messagesFor(governanceMessages).linkArtistCredit; },
  get split_credit() { return messagesFor(governanceMessages).linkSplitCredit; },
};

/** 外部发行的一行说明：《标题》— 艺人（年份 · 地区），空的部分不写。 */
function externalReleaseText(external: { title: string; artist: string; date: string; country: string }): string {
  const m = messagesFor(governanceMessages);
  const detail = [external.date.slice(0, 4), external.country].filter((part) => part !== "").join(" · ");
  const title = external.title === "" ? m.externalRelease : m.work(external.title);
  return m.externalReleaseText(title, external.artist, detail);
}

/** 模型归组的一句说明：几个文件归成几张专辑、几碟。每行是一个文件的归法。 */
export function localGroupingText(rows: readonly { album?: unknown; disc?: unknown }[]): string {
  const m = messagesFor(governanceMessages);
  const albums = new Set(rows.map((row) => row.album)).size;
  const discs = new Set(rows.map((row) => `${String(row.album)}/${String(row.disc)}`)).size;
  return albums === 1 ? m.groupedOne(rows.length, discs) : m.groupedMany(rows.length, albums);
}

function sameValue(a: FieldJSON | null, b: FieldJSON | null): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

function linesOf(changes: OperationChangesDTO | null, reverse: boolean): string[] {
  const m = messagesFor(governanceMessages);
  if (changes === null) return [m.cannotShow];
  // 艺人的治理：合并写“‘甲’并入‘乙’”，拆开写拆出到谁，改名写“主名：前 → 后”（改回自动时注明）；撤销（M7 G）时反过来写。
  if (changes.kind === "artist_merge") {
    const scope = artistScopeText(changes);
    if (reverse) return [m.splitFrom(changes.source.name, changes.target.name), ...(scope === "" ? [] : [m.involves(scope)])];
    return [m.mergedInto(changes.source.name, changes.target.name), ...(scope === "" ? [] : [m.involves(scope)])];
  }
  if (changes.kind === "artist_split") {
    const scope = artistScopeText(changes);
    const how = changes.mode === "aliases" ? m.splitAliases : m.splitByAlbum;
    return [m.splitAction(changes.source.name, how, changes.target.name), ...(scope === "" ? [] : [m.involves(scope)])];
  }
  if (changes.kind === "artist_alias_add" || changes.kind === "artist_alias_remove") {
    const added = (changes.kind === "artist_alias_add") !== reverse;
    return [added ? m.aliasAdded(changes.name) : m.aliasRemoved(changes.name)];
  }
  if (changes.kind === "artist_rename") {
    if (reverse) return [m.renamed(changes.to.name, changes.from.name, false)];
    return [m.renamed(changes.from.name, changes.to.name, changes.to.source === "auto")];
  }
  if (changes.kind === "artist_candidate_ignore") {
    const ignored = reverse ? !changes.ignored : changes.ignored;
    return [ignored ? m.ignoreDuplicate(changes.other_artist.name) : m.restoreDuplicate(changes.other_artist.name)];
  }
  if (changes.kind === "release_group_change") {
    return reverse ? [m.movedBack(changes.to.group_title, changes.from.group_title)] : [m.moved(changes.from.group_title, changes.to.group_title)];
  }
  if (changes.kind === "release_group_default") {
    const [from, to] = reverse ? [changes.to, changes.from] : [changes.from, changes.to];
    return [m.defaultChanged(defaultVersionText(from.default), defaultVersionText(to.default))];
  }
  if (changes.kind === "release_claim") {
    const source = m.claimSource(changes.source.title, changes.source.visible);
    // 撤销记录（没有 moved 与 skipped），以及撤销认领之前的确认（reverse），都只能说修改回到了旧版本。
    if (reverse || changes.moved === undefined || changes.skipped === undefined) return [m.giveBack(source)];
    const moved = claimPartsText(changes.moved);
    const kept = claimPartsText(changes.skipped);
    return [
      moved === null ? m.claimedNone(source) : m.claimed(source, moved),
      ...(kept === null ? [] : [m.keptOwn(kept)]),
    ];
  }
  // 模型修正（ADR 0010 第 3 节）：写出这次修正了几个字段；撤销是回到修正前的值。逐字段的前后与出处在自动整理页的“模型修正的专辑”里。
  if (changes.kind === "model_correction") {
    return reverse ? [m.restoredBeforeModel] : [m.modelCorrectedFields(changes.fields)];
  }
  if (changes.kind === "model_correction_withdrawal") return [m.withdrawalNote];
  if (changes.kind === "curation_match_dismissal") {
    const sources = (changes.source === "" ? (changes.sources ?? []) : [changes.source]).map(sourceName).join(m.listJoin);
    if (sources === "") return [reverse ? m.backToPending : m.noExternalMatch(changes.reason)];
    return [reverse ? m.backToConflicts(sources) : m.noCandidateMatched(sources, changes.reason)];
  }
  if (changes.kind === "verification_decision") {
    return reverse ? [m.backToIdentity] : [changes.reason];
  }
  // 模型归组：写出归成几张专辑、几碟；撤销（或分配为空）就是恢复为扫描时的归组，之后按目录重扫。
  if (changes.kind === "local_model_grouping") {
    const to = reverse ? changes.previous : changes.assignments;
    return [to === null || to.length === 0 ? m.restoredScanGrouping : localGroupingText(to)];
  }
  // 发行整张并入（M7 H）：来源的碟接在这个版本后面；撤销时把碟还给来源，来源恢复为单独的发行。
  if (changes.kind === "release_merge" || changes.kind === "release_auto_merge") {
    const discs = changes.medium_count === 0 ? "" : m.discsParen(changes.medium_count);
    return reverse ? [m.separatedAgain(changes.source.title, discs)] : [m.mergedWhole(changes.source.title, discs)];
  }
  if (changes.kind === "release_issue_review") {
    const [from, to] = reverse ? [changes.to, changes.from] : [changes.from, changes.to];
    const trackCount = (to.reviewed ? to : from).track_count;
    const label = trackCount === null ? reviewIssueLabel(changes.issue) : m.issueTracks(reviewIssueLabel(changes.issue), trackCount);
    return [m.reviewed(label, to.reviewed)];
  }
  // 外部封面与外部歌词只在本地没有时补上，撤销就是去掉；本地的封面与歌词不受影响。
  if (changes.kind === "release_external_artwork") {
    const what = m.artworkWhat(changes.artwork.width, changes.artwork.height, sourceName(changes.source));
    return [reverse ? m.removeArtwork(what) : m.fillIn(what)];
  }
  if (changes.kind === "track_external_lyrics") {
    const what = m.lyricsWhat(changes.lyrics_kind === "synced", changes.lines, sourceName(changes.source));
    return [reverse ? m.removeLyrics(changes.track.title, what) : m.fillLyrics(changes.track.title, what)];
  }
  if (changes.kind === "artist_external_artwork") {
    const what = m.artistArtworkWhat(changes.artwork.width, changes.artwork.height, sourceName(changes.source));
    return [reverse ? m.removeAuto(what) : m.fillIn(what)];
  }
  if (changes.kind === "artist_external_bio") {
    const what = m.bioWhat(changes.lang === "zh", changes.length, sourceName(changes.source));
    return [reverse ? m.removeAuto(what) : m.fillInJoined(what)];
  }
  if (changes.kind === "artist_manual_image") {
    const [from, to] = reverse ? [changes.to, changes.from] : [changes.from, changes.to];
    const size = (image: { width: number; height: number } | null) => (image === null ? "" : `${image.width}×${image.height}`);
    if (to === null) return [m.artistImageDeleted(size(from))];
    return [from === null ? m.artistImageSet(size(to)) : m.artistImageReplaced(size(from), size(to))];
  }
  if (changes.kind === "artist_manual_bio") {
    const [from, to] = reverse ? [changes.to, changes.from] : [changes.from, changes.to];
    const chinese = (to ?? from)?.lang === "zh";
    if (to === null) return [m.artistBioDeleted(chinese, from?.length ?? 0)];
    return [from === null ? m.artistBioWritten(chinese, to.length) : m.artistBioRewritten(chinese, from.length, to.length)];
  }
  if (changes.kind === "artist_link") {
    const links = Object.entries(changes.links).map(([source, id]) => `${sourceName(source)} ${id}`).join(m.listJoin);
    const media = [changes.removed_images === 0 ? null : m.imageCount(changes.removed_images), changes.removed_bios === 0 ? null : m.bioCount(changes.removed_bios)].filter((part) => part !== null).join(m.listJoin);
    if (reverse) return [m.artistUnlinked(links), ...(media === "" ? [] : [m.alsoRestored(media)])];
    return [m.artistLinked(links), ...(media === "" ? [] : [m.alsoRemoved(media)])];
  }
  if (changes.kind === "release_external_description") {
    const what = m.descriptionWhat(changes.lang === "zh", Array.from(changes.text).length, sourceName(changes.source));
    return [reverse ? m.removeAuto(what) : m.fillInJoined(what)];
  }
  // 管理员的介绍：撤销记录的前后与原记录相反，所以同一写法读起来就是恢复。
  if (changes.kind === "release_manual_description") {
    const [from, to] = reverse ? [changes.after, changes.before] : [changes.before, changes.after];
    const length = (snapshot: { text: string } | null) => (snapshot === null ? 0 : Array.from(snapshot.text).length);
    if (to === null) return [m.descriptionRemoved(length(from))];
    if (from === null) return [m.descriptionWritten(length(to))];
    return [m.descriptionRewritten(length(from), length(to))];
  }
  // 外部对应：撤销就是去掉这些对应（专辑与曲目的对应一并去掉）。
  if (changes.kind === "external_link") {
    const source = sourceName(changes.source);
    const tracks = changes.links.filter((link) => link.object_type === "track").length;
    const artists = changes.links.filter((link) => link.object_type === "artist").length;
    const album = changes.links.some((link) => link.object_type === "release_group");
    // 只认定到外部专辑（发行组）这一层时，没有具体版本的对应。
    const groupOnly = changes.links.some((link) => link.object_type === "release_group_match") && !changes.links.some((link) => link.object_type === "release");
    const extra = [album ? m.linkAlbum : null, tracks === 0 ? null : m.linkTracks(tracks), artists === 0 ? null : m.linkArtists(artists)].filter((part) => part !== null).join(m.listJoin);
    const what = m.linkWhat(source, groupOnly, externalReleaseText(changes.external));
    if (reverse) return [m.unlink(what), ...(extra === "" ? [] : [m.alsoUnlink(extra)])];
    return [m.link(what), m.linkBasis(linkMethodLabels[changes.method] ?? changes.method, extra)];
  }
  // 曲目字段（M7 I）：每行带曲目名，字段名是“曲目标题”“曲目艺人”。
  if (changes.kind === "track_correction") {
    return changes.fields.map((field) => {
      const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
      const note = to.correction === null ? m.restoredScanOrAuto : "";
      return m.trackFieldChange(changes.track.title, trackFieldLabel(field.field), displayValue(from.effective, field.field), displayValue(to.effective, field.field), note);
    });
  }
  if (changes.kind === "track_auto_correction") {
    return changes.fields.map((field) => {
      const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
      const label = m.trackFieldLabel(changes.track.title, trackFieldLabel(field.field));
      if (sameValue(from.effective, to.effective)) return m.autoChanged(label, trackAutoText(from.auto, field.field), trackAutoText(to.auto, field.field));
      return m.valueChange(label, displayValue(from.effective, field.field), displayValue(to.effective, field.field), to.auto === null ? m.autoCanceled : "");
    });
  }
  // 自动值作废：依据的扫描值变了，显示回到新的扫描值；撤销是恢复自动值（撤销记录的前后已经对调，所以按结果有没有自动值来写）。
  if (changes.kind === "release_auto_invalidation" || changes.kind === "track_auto_invalidation") {
    const prefix = changes.kind === "track_auto_invalidation" ? m.work(changes.track.title) : "";
    return changes.fields.map((field) => {
      const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
      const label = `${prefix}${changes.kind === "track_auto_invalidation" ? trackFieldLabel(field.field) : releaseFieldLabel(field.field)}`;
      const restored = to.auto !== null;
      if (sameValue(from.effective, to.effective)) return restored ? m.autoRestoredSame(label) : m.invalidatedSame(label);
      return m.valueChange(label, displayValue(from.effective, field.field), displayValue(to.effective, field.field), restored ? m.restoreAuto : m.tagChanged);
    });
  }
  if (changes.kind === "release_auto_correction") {
    return changes.fields.map((field) => {
      const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
      const label = releaseFieldLabel(field.field);
      // 人工修改与文件里的值排在外部值前面：它们在时自动值不显示，显示的值没有变，这时写自动值本身的变化并说明原因。
      if (sameValue(from.effective, to.effective)) return m.autoChanged(label, autoText(from.auto, field.field), autoText(to.auto, field.field));
      const note = to.auto === null ? m.autoCanceled : to.auto.mode === "null" ? m.blankParen : "";
      return m.valueChange(label, displayValue(from.effective, field.field), displayValue(to.effective, field.field), note);
    });
  }
  return changes.fields.map((field) => {
    const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
    const note = to.correction === null ? m.restoredScan : to.correction.mode === "null" ? m.blankParen : "";
    return m.valueChange(releaseFieldLabel(field.field), displayValue(from.effective, field.field), displayValue(to.effective, field.field), note);
  });
}

// 撤销记录里带的是被撤销的那一份内容、不分前后的改动。
const undoneContentKinds: ReadonlySet<ChangeKind> = new Set([
  "release_external_artwork",
  "track_external_lyrics",
  "artist_external_artwork",
  "artist_external_bio",
  "release_external_description",
  "external_link",
  "artist_link",
  "release_merge",
  "release_auto_merge",
  "artist_merge",
  "artist_rename",
  "artist_alias_add",
  "artist_alias_remove",
  "artist_candidate_ignore",
  "curation_match_dismissal",
  "verification_decision",
]);

/**
 * 这条记录改了什么。撤销记录的前后状态与它撤销的操作相反，所以同样的写法读起来就是“恢复成了什么”；
 * 带着被撤销那一份内容的（undoneContentKinds）没有前后可换，按撤销写成“移除”“解除”或“恢复”。
 */
export function changeLines(item: Pick<OperationItemDTO, "changes"> & Partial<Pick<OperationItemDTO, "type">>): string[] {
  return linesOf(item.changes, item.type === "revert" && item.changes !== null && undoneContentKinds.has(item.changes.kind));
}

/** 撤销这条记录会把什么改回去：撤销前的确认对话框用它说明影响。 */
export function revertLines(item: Pick<OperationItemDTO, "changes">): string[] {
  return linesOf(item.changes, true);
}

const artistEditTypes: ReadonlySet<OperationItemDTO["type"]> = new Set([
  "artist_merge",
  "artist_rename",
  "artist_alias_add",
  "artist_alias_remove",
  "artist_candidate_ignore",
  "artist_manual_image",
  "artist_manual_bio",
  "artist_link",
]);

/** 这条记录现在为什么不能撤销（可以撤销时是 null）：列表在“撤销”按钮的位置写出原因，不让用户猜。 */
export function notRevertibleReason(item: Pick<OperationItemDTO, "type" | "revertible" | "reverted_by" | "release" | "album">): string | null {
  const m = messagesFor(governanceMessages);
  if (item.revertible) return null;
  if (item.type === "revert") return m.stDone;
  // 拆分不可撤销（M7 G）：它就是纠正错误合并的手段，需要时再合并。
  if (item.type === "artist_split") return m.stCanRemerge;
  if (item.reverted_by !== null) return m.stReverted;
  if (item.type === "other") return m.cannotUndo;
  // 艺人的合并、改名、别名、忽略候选、图片、简介与外部匹配：撤不了是这位艺人之后又有修改（倒序撤销更晚的那些之后就能撤）。
  if (artistEditTypes.has(item.type)) return m.stChangedLater;
  // 自动补全的撤销不看专辑是否可见，也不受之后的人工修改影响：撤不了只可能是同一个字段又被更晚的自动整理改写了。
  if (item.type === "release_auto_correction" || item.type === "track_auto_correction") return m.stRewrittenByCuration;
  // 曲目的人工修改：撤不了是这首曲目之后又被修改过，或已经不在库里。
  if (item.type === "track_correction") return m.stTrackChanged;
  // 外部封面与外部歌词同理：撤不了只可能是它已经不在了（恢复备份后图片文件丢失、被新的一张替换）。
  if (item.type === "release_external_artwork" || item.type === "track_external_lyrics" || item.type === "artist_external_artwork" || item.type === "artist_external_bio" || item.type === "release_external_description") return m.stReplaced;
  // 外部对应从不被替换：撤不了只可能是其中某一项已经不在（被别的撤销去掉了）。
  if (item.type === "external_link") return m.stMatchChanged;
  // 认领的撤销不要求新版本可见（它的目的就是把修改还给旧版本），所以不写“专辑已不可见”：能不能撤销只看之后有没有修改。
  if (item.type === "release_claim") return m.stChangedLater;
  // 整张并入：撤不了是被并入的版本之后又被改动，或（自动合并）之后又有人工的归组、认领或合并。
  if (item.type === "release_merge" || item.type === "release_auto_merge") return m.stChangedLater;
  // 目标是发行的记录看发行，目标是专辑的记录看专辑：专辑没有可见版本了，就没有可以撤销的东西。
  const target = item.release ?? item.album;
  if (target === null || !target.visible) return m.stAlbumHidden;
  return m.stChangedLater;
}
