import type { FieldJSON } from "../catalog/api/decoders";
import type { ClaimSummaryDTO, DefaultVersionDTO, OperationChangesDTO, OperationItemDTO, OperationOriginDTO } from "./api/decoders";
import { displayValue, releaseFieldLabel, reviewIssueLabel, trackFieldLabel } from "./labels";

/**
 * 操作的来源标签：审查批准后自动执行的写“管家（审查通过）”（C7），管家确认方案后执行的写“管家（确认）”，管家直接执行的写“管家（直接执行）”，
 * MCP 令牌写“MCP”；后台自动整理写“自动整理 · 来源标识”（标识缺失时只写“自动整理”）；没有来源（页面上的操作）是 null。
 * 审查转给用户、由用户确认执行的项仍是“管家（确认）”。
 */
export function operationOriginLabel(origin: OperationOriginDTO | null | undefined): string | null {
  if (origin === null || origin === undefined || origin.source === "web") return null;
  if (origin.source === "mcp") return "MCP";
  if (origin.source === "curation") return origin.provider === null || origin.provider === undefined || origin.provider === "" ? "自动整理" : `自动整理 · ${sourceName(origin.provider)}`;
  const reviewed = origin.review_id !== null && origin.review_id !== undefined && (origin.review_decision ?? "approved") === "approved";
  if (reviewed) return "管家（审查通过）";
  return origin.plan_id === null || origin.plan_id === undefined ? "管家（直接执行）" : "管家（确认）";
}

// 外部源的显示名：已知的内置源写名字，其他的写标识本身（标识来自后端的声明，不是用户输入）。
const sourceNames: Record<string, string> = {
  local_tracks: "本地曲目",
  musicbrainz: "MusicBrainz",
  coverartarchive: "Cover Art Archive",
  lrclib: "LRCLIB",
  wikidata: "Wikidata",
  commons: "Wikimedia Commons",
  wikipedia: "维基百科",
  fanarttv: "Fanart.tv",
  theaudiodb: "TheAudioDB",
  acoustid: "AcoustID",
  web_search: "网络搜索",
  // 模型依据库内写法写入的修改（整理链 E），不是外部源，但按同样的方式筛选与撤销。
  library_evidence: "库内佐证",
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

/** 记录自己的类型：修正、归组、默认版本、核对与认领按它改的东西命名；撤销记录写“撤销”，并说明撤销的是哪一类（记录坏了读不出改动时只写“撤销”）。 */
export function operationTypeLabel(item: Pick<OperationItemDTO, "type" | "changes">): string {
  switch (item.type) {
    case "release_correction":
      return "修改发行信息";
    case "release_group_change":
      return "调整归组";
    case "release_group_default":
      return "设定默认发行";
    case "release_issue_review":
      return "核对问题";
    case "release_claim":
      return "认领";
    case "release_merge":
      return "合并发行";
    case "release_auto_merge":
      return "自动合并发行";
    case "local_model_grouping":
      return "模型归组";
    case "release_auto_correction":
      return item.changes?.kind === "release_auto_invalidation" ? "自动值作废" : "自动补全发行信息";
    case "track_correction":
      return "修改曲目信息";
    case "track_auto_correction":
      return item.changes?.kind === "track_auto_invalidation" ? "曲目的自动值作废" : "自动补全曲目信息";
    case "release_external_artwork":
      return "自动补全封面";
    case "track_external_lyrics":
      return "自动补全歌词";
    case "artist_external_artwork":
      return "自动补全艺人图片";
    case "artist_external_bio":
      return "自动补全艺人简介";
    case "external_link":
      return "匹配外部信息";
    case "artist_merge":
      return "合并艺人";
    case "artist_split":
      return "拆分艺人";
    case "artist_rename":
      return "修改艺人主名";
    case "artist_alias_add":
      return "添加艺人别名";
    case "artist_alias_remove":
      return "删除艺人别名";
    case "artist_candidate_ignore":
      return item.changes?.kind === "artist_candidate_ignore" && !item.changes.ignored ? "恢复重复艺人提示" : "忽略重复艺人提示";
    case "model_correction":
      return "模型修正";
    case "model_correction_withdrawal":
      return "撤销单张专辑的模型修正";
    case "curation_match_dismissal":
      return "确认不匹配外部信息";
    case "verification_decision":
      return item.changes?.kind === "verification_decision" && item.changes.verdict === "keep" ? "保留现有署名" : "确认不是同一位";
    case "revert":
      if (item.changes?.kind === "release_correction") return "撤销修改";
      if (item.changes?.kind === "release_group_change") return "撤销归组调整";
      if (item.changes?.kind === "release_group_default") return "撤销默认发行调整";
      if (item.changes?.kind === "release_issue_review") return "撤销核对";
      if (item.changes?.kind === "release_claim") return "撤销认领";
      if (item.changes?.kind === "release_merge" || item.changes?.kind === "release_auto_merge") return "撤销合并";
      if (item.changes?.kind === "local_model_grouping") return "撤销模型归组";
      if (item.changes?.kind === "model_correction") return "撤销模型修正";
      if (item.changes?.kind === "release_auto_correction") return "撤销自动补全";
      if (item.changes?.kind === "track_correction") return "撤销曲目修改";
      if (item.changes?.kind === "track_auto_correction") return "撤销曲目的自动补全";
      if (item.changes?.kind === "release_auto_invalidation") return "恢复作废的自动值";
      if (item.changes?.kind === "track_auto_invalidation") return "恢复曲目作废的自动值";
      if (item.changes?.kind === "release_external_artwork") return "撤销自动补全的封面";
      if (item.changes?.kind === "track_external_lyrics") return "撤销自动补全的歌词";
      if (item.changes?.kind === "artist_external_artwork") return "撤销自动补全的艺人图片";
      if (item.changes?.kind === "artist_external_bio") return "撤销自动补全的艺人简介";
      if (item.changes?.kind === "external_link") return "解除外部匹配";
      if (item.changes?.kind === "curation_match_dismissal") return "撤销确认不匹配";
      if (item.changes?.kind === "verification_decision") return "撤销身份核对";
      if (item.changes?.kind === "artist_merge") return "撤销合并艺人";
      if (item.changes?.kind === "artist_rename") return "撤销修改主名";
      if (item.changes?.kind === "artist_alias_add") return "撤销添加别名";
      if (item.changes?.kind === "artist_alias_remove") return "撤销删除别名";
      if (item.changes?.kind === "artist_candidate_ignore") return item.changes.ignored ? "撤销忽略提示" : "撤销恢复提示";
      return "撤销";
  }
}

/** 默认版本的显示：没有指定是“自动选择”；指定的版本写《标题》，年份与版本说明有才写，如“《Sample》（2015 · Remaster）”。 */
export function defaultVersionText(version: DefaultVersionDTO | null): string {
  if (version === null) return "自动选择";
  const detail = [version.year === null ? null : String(version.year), version.edition].filter((part) => part !== null).join(" · ");
  return detail === "" ? `《${version.title}》` : `《${version.title}》（${detail}）`;
}

/** 认领迁移了（或保留了）哪几类：修正写字段名，专辑、默认版本与核对写类别，如“修正 标题、流派；专辑；默认版本；核对 来源类型”。没有内容时是 null。 */
function claimPartsText(summary: ClaimSummaryDTO): string | null {
  const parts = [
    summary.corrections.length === 0 ? null : `修正 ${summary.corrections.map((field) => releaseFieldLabel(field)).join("、")}`,
    summary.track_corrections === undefined ? null : `曲目修正 ${summary.track_corrections} 项`,
    summary.album ? "专辑" : null,
    summary.defaults === 0 ? null : summary.defaults === 1 ? "默认发行" : `默认发行（${summary.defaults} 张专辑）`,
    summary.links === undefined ? null : `外部匹配 ${summary.links} 项`,
    summary.suppressions === undefined ? null : `已忽略 ${summary.suppressions} 项`,
    summary.match_dismissals === undefined ? null : `确认不匹配 ${summary.match_dismissals} 项`,
    summary.reviews.length === 0 ? null : `核对 ${summary.reviews.map((issue) => reviewIssueLabel(issue)).join("、")}`,
  ].filter((part) => part !== null);
  return parts.length === 0 ? null : parts.join("；");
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
  return [
    scope.name_count === 0 ? null : `${scope.name_count} 个名称`,
    scope.release_count === 0 ? null : `${scope.release_count} 个发行`,
    scope.track_count === 0 ? null : `${scope.track_count} 首曲目`,
  ]
    .filter((part) => part !== null)
    .join("、");
}

/** 自动层的一个值：没有自动值写“无”，明确留空写“留空”，其余写值本身。 */
type HistoryIntent = { mode: "set" | "null"; value?: FieldJSON | undefined };

function autoText(auto: HistoryIntent | null, field: string): string {
  if (auto === null) return "无";
  return auto.mode === "null" || auto.value === undefined ? "留空" : displayValue(auto.value, field);
}

/** 曲目的自动值：没有写“（无）”（与曲目记录原来的写法一致）。 */
function trackAutoText(auto: HistoryIntent | null, field: string): string {
  if (auto === null) return "（无）";
  return auto.mode === "null" || auto.value === undefined ? "留空" : displayValue(auto.value, field);
}

// 匹配依据的中文名：程序层的六种依据；以后新增的（如模型判断）按标识原样显示。
const linkMethodLabels: Record<string, string> = { tag_id: "标签里的编号", barcode: "条码", catalog_number: "厂牌编号", isrc: "ISRC", disc_id: "光盘目录", acoustid: "声学指纹", search: "标题、艺人与曲目结构", model: "模型判断" };

/** 外部发行的一行说明：《标题》— 艺人（年份 · 地区），空的部分不写。 */
function externalReleaseText(external: { title: string; artist: string; date: string; country: string }): string {
  const detail = [external.date.slice(0, 4), external.country].filter((part) => part !== "").join(" · ");
  const title = external.title === "" ? "外部发行" : `《${external.title}》`;
  return `${title}${external.artist === "" ? "" : `— ${external.artist}`}${detail === "" ? "" : `（${detail}）`}`;
}

function sameValue(a: FieldJSON | null, b: FieldJSON | null): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

function linesOf(changes: OperationChangesDTO | null, reverse: boolean): string[] {
  if (changes === null) return ["无法显示修改内容"];
  // 艺人的治理：合并写“‘甲’并入‘乙’”，拆开写拆出到谁，改名写“主名：前 → 后”（改回自动时注明）；撤销（M7 G）时反过来写。
  if (changes.kind === "artist_merge") {
    const scope = artistScopeText(changes);
    if (reverse) return [`“${changes.source.name}”从“${changes.target.name}”中拆分出来`, ...(scope === "" ? [] : [`涉及 ${scope}`])];
    return [`“${changes.source.name}”并入“${changes.target.name}”`, ...(scope === "" ? [] : [`涉及 ${scope}`])];
  }
  if (changes.kind === "artist_split") {
    const scope = artistScopeText(changes);
    const how = changes.mode === "aliases" ? "将别名拆分为" : "按专辑将署名分配给";
    return [`从“${changes.source.name}”${how}“${changes.target.name}”`, ...(scope === "" ? [] : [`涉及 ${scope}`])];
  }
  if (changes.kind === "artist_alias_add" || changes.kind === "artist_alias_remove") {
    const added = (changes.kind === "artist_alias_add") !== reverse;
    return [added ? `添加别名“${changes.name}”` : `删除别名“${changes.name}”`];
  }
  if (changes.kind === "artist_rename") {
    if (reverse) return [`主名：${changes.to.name} → ${changes.from.name}`];
    const note = changes.to.source === "auto" ? "（按最常见的写法）" : "";
    return [`主名：${changes.from.name} → ${changes.to.name}${note}`];
  }
  if (changes.kind === "artist_candidate_ignore") {
    const ignored = reverse ? !changes.ignored : changes.ignored;
    return [ignored ? `不再提示与“${changes.other_artist.name}”重复` : `恢复与“${changes.other_artist.name}”重复的提示`];
  }
  if (changes.kind === "release_group_change") {
    return reverse ? [`从《${changes.to.group_title}》移回《${changes.from.group_title}》`] : [`从《${changes.from.group_title}》移到《${changes.to.group_title}》`];
  }
  if (changes.kind === "release_group_default") {
    const [from, to] = reverse ? [changes.to, changes.from] : [changes.from, changes.to];
    return [`默认发行：${defaultVersionText(from.default)} → ${defaultVersionText(to.default)}`];
  }
  if (changes.kind === "release_claim") {
    const source = `《${changes.source.title}》${changes.source.visible ? "" : "（已不可见）"}`;
    // 撤销记录（没有 moved 与 skipped），以及撤销认领之前的确认（reverse），都只能说修改回到了旧版本。
    if (reverse || changes.moved === undefined || changes.skipped === undefined) return [`将迁移的修改还给${source}`];
    const moved = claimPartsText(changes.moved);
    const kept = claimPartsText(changes.skipped);
    return [
      moved === null ? `从${source}认领：未迁移任何修改` : `从${source}认领：${moved}`,
      ...(kept === null ? [] : [`保留此发行原有的：${kept}`]),
    ];
  }
  // 模型修正（ADR 0010 第 3 节）：写出这次修正了几个字段；撤销是回到修正前的值。逐字段的前后与出处在自动整理页的“模型修正的专辑”里。
  if (changes.kind === "model_correction") {
    return reverse ? ["恢复为模型修正之前的值"] : [`按本地文件名和标签修正 ${changes.fields} 个字段`];
  }
  if (changes.kind === "model_correction_withdrawal") return ["撤销此专辑的模型修正，同一目录中其他专辑的修正保留"];
  if (changes.kind === "curation_match_dismissal") {
    return reverse ? [`回到${sourceName(changes.source)}的待处理冲突`] : [`与${sourceName(changes.source)}的候选均不匹配：${changes.reason}`];
  }
  if (changes.kind === "verification_decision") {
    return reverse ? ["回到待核对的身份建议"] : [changes.reason];
  }
  // 模型归组：写出归成几张专辑、几碟；撤销（或分配为空）就是恢复为扫描时的归组，之后按目录重扫。
  if (changes.kind === "local_model_grouping") {
    const to = reverse ? changes.previous : changes.assignments;
    if (to === null || to.length === 0) return ["恢复为扫描时的归组"];
    const albums = new Set(to.map((row) => row.album)).size;
    const discs = new Set(to.map((row) => `${row.album}/${row.disc}`)).size;
    return [albums === 1 ? `按模型判断将 ${to.length} 个文件归为一张专辑${discs > 1 ? `（${discs} 碟）` : ""}` : `按模型判断将 ${to.length} 个文件分为 ${albums} 张专辑`];
  }
  // 发行整张并入（M7 H）：来源的碟接在这个版本后面；撤销时把碟还给来源，来源恢复为单独的发行。
  if (changes.kind === "release_merge" || changes.kind === "release_auto_merge") {
    const discs = changes.medium_count === 0 ? "" : `（${changes.medium_count} 碟）`;
    return reverse ? [`《${changes.source.title}》恢复为单独的发行${discs}`] : [`将《${changes.source.title}》整张并入${discs}`];
  }
  if (changes.kind === "release_issue_review") {
    const [from, to] = reverse ? [changes.to, changes.from] : [changes.from, changes.to];
    const trackCount = (to.reviewed ? to : from).track_count;
    const label = trackCount === null ? reviewIssueLabel(changes.issue) : `${reviewIssueLabel(changes.issue)}（${trackCount} 首）`;
    return [`${label}：${to.reviewed ? "标记为已核对" : "取消核对"}`];
  }
  // 外部封面与外部歌词只在本地没有时补上，撤销就是去掉；本地的封面与歌词不受影响。
  if (changes.kind === "release_external_artwork") {
    const what = `${changes.artwork.width}×${changes.artwork.height} 的封面，来自 ${sourceName(changes.source)}`;
    return [reverse ? `移除自动补全的封面（${what}）` : `补全 ${what}`];
  }
  if (changes.kind === "track_external_lyrics") {
    const what = `${changes.lyrics_kind === "synced" ? "同步歌词" : "歌词"}（${changes.lines} 行），来自 ${sourceName(changes.source)}`;
    return [reverse ? `移除为《${changes.track.title}》自动补全的${what}` : `为《${changes.track.title}》补全${what}`];
  }
  if (changes.kind === "artist_external_artwork") {
    const what = `${changes.artwork.width}×${changes.artwork.height} 的艺人图片，来自 ${sourceName(changes.source)}`;
    return [reverse ? `移除自动补全的${what}` : `补全 ${what}`];
  }
  if (changes.kind === "artist_external_bio") {
    const what = `${changes.lang === "zh" ? "中文" : "英文"}简介（${changes.length} 字），来自 ${sourceName(changes.source)}`;
    return [reverse ? `移除自动补全的${what}` : `补全${what}`];
  }
  // 外部对应：撤销就是去掉这些对应（专辑与曲目的对应一并去掉）。
  if (changes.kind === "external_link") {
    const source = sourceName(changes.source);
    const tracks = changes.links.filter((link) => link.object_type === "track").length;
    const artists = changes.links.filter((link) => link.object_type === "artist").length;
    const album = changes.links.some((link) => link.object_type === "release_group");
    // 只认定到外部专辑（发行组）这一层时，没有具体版本的对应。
    const groupOnly = changes.links.some((link) => link.object_type === "release_group_match") && !changes.links.some((link) => link.object_type === "release");
    const extra = [album ? "专辑" : null, tracks === 0 ? null : `${tracks} 首曲目`, artists === 0 ? null : `${artists} 位艺人`].filter((part) => part !== null).join("、");
    const what = `${source}${groupOnly ? " 的专辑" : ""}：${externalReleaseText(changes.external)}`;
    if (reverse) return [`解除与 ${what} 的匹配`, ...(extra === "" ? [] : [`同时移除${extra}的匹配`])];
    return [`匹配 ${what}`, `依据${linkMethodLabels[changes.method] ?? changes.method}${extra === "" ? "" : `，同时匹配${extra}`}`];
  }
  // 曲目字段（M7 I）：每行带曲目名，字段名是“曲目标题”“曲目艺人”。
  if (changes.kind === "track_correction") {
    return changes.fields.map((field) => {
      const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
      const note = to.correction === null ? "（恢复为扫描值或自动补全的值）" : "";
      return `《${changes.track.title}》${trackFieldLabel(field.field)}：${displayValue(from.effective, field.field)} → ${displayValue(to.effective, field.field)}${note}`;
    });
  }
  if (changes.kind === "track_auto_correction") {
    return changes.fields.map((field) => {
      const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
      const label = `《${changes.track.title}》${trackFieldLabel(field.field)}`;
      if (sameValue(from.effective, to.effective)) return `${label}：自动值 ${trackAutoText(from.auto, field.field)} → ${trackAutoText(to.auto, field.field)}（页面显示的仍是人工修改或文件中的值）`;
      return `${label}：${displayValue(from.effective, field.field)} → ${displayValue(to.effective, field.field)}${to.auto === null ? "（取消自动补全）" : ""}`;
    });
  }
  // 自动值作废：依据的扫描值变了，显示回到新的扫描值；撤销是恢复自动值。
  if (changes.kind === "release_auto_invalidation" || changes.kind === "track_auto_invalidation") {
    const prefix = changes.kind === "track_auto_invalidation" ? `《${changes.track.title}》` : "";
    return changes.fields.map((field) => {
      const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
      const label = `${prefix}${changes.kind === "track_auto_invalidation" ? trackFieldLabel(field.field) : releaseFieldLabel(field.field)}`;
      const note = reverse ? "（恢复自动值）" : "（标签已更改，自动值作废）";
      if (sameValue(from.effective, to.effective)) return `${label}：自动值作废，显示不变（页面显示的是人工修改或文件中的值）`;
      return `${label}：${displayValue(from.effective, field.field)} → ${displayValue(to.effective, field.field)}${note}`;
    });
  }
  if (changes.kind === "release_auto_correction") {
    return changes.fields.map((field) => {
      const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
      const label = releaseFieldLabel(field.field);
      // 人工修改与文件里的值排在外部值前面：它们在时自动值不显示，显示的值没有变，这时写自动值本身的变化并说明原因。
      if (sameValue(from.effective, to.effective)) return `${label}：自动值 ${autoText(from.auto, field.field)} → ${autoText(to.auto, field.field)}（页面显示的仍是人工修改或文件中的值）`;
      const note = to.auto === null ? "（取消自动补全）" : to.auto.mode === "null" ? "（留空）" : "";
      return `${label}：${displayValue(from.effective, field.field)} → ${displayValue(to.effective, field.field)}${note}`;
    });
  }
  return changes.fields.map((field) => {
    const [from, to] = reverse ? [field.after, field.before] : [field.before, field.after];
    const note = to.correction === null ? "（恢复为扫描值）" : to.correction.mode === "null" ? "（留空）" : "";
    return `${releaseFieldLabel(field.field)}：${displayValue(from.effective, field.field)} → ${displayValue(to.effective, field.field)}${note}`;
  });
}

/**
 * 这条记录改了什么。撤销记录的前后状态与它撤销的操作相反，所以同样的写法读起来就是“恢复成了什么”。
 * 自动补的封面、歌词、外部对应与整张并入例外：它们的撤销记录带的是被撤销的那一份（不分前后），所以按记录的类型写成“去掉”或“恢复”。
 */
export function changeLines(item: Pick<OperationItemDTO, "changes"> & Partial<Pick<OperationItemDTO, "type">>): string[] {
  const kind = item.changes?.kind;
  const removal =
    item.type === "revert" &&
    (kind === "release_external_artwork" || kind === "track_external_lyrics" || kind === "artist_external_artwork" || kind === "artist_external_bio" || kind === "external_link" || kind === "release_merge" || kind === "release_auto_merge" || kind === "verification_decision");
  return linesOf(item.changes, removal);
}

/** 撤销这条记录会把什么改回去：撤销前的确认对话框用它说明影响。 */
export function revertLines(item: Pick<OperationItemDTO, "changes">): string[] {
  return linesOf(item.changes, true);
}

/** 这条记录现在为什么不能撤销（可以撤销时是 null）：列表在“撤销”按钮的位置写出原因，不让用户猜。 */
export function notRevertibleReason(item: Pick<OperationItemDTO, "type" | "revertible" | "reverted_by" | "release" | "album">): string | null {
  if (item.revertible) return null;
  if (item.type === "revert") return "已完成";
  // 拆分不可撤销（M7 G）：它就是纠正错误合并的手段，需要时再合并。
  if (item.type === "artist_split") return "需要时可以重新合并";
  if (item.reverted_by !== null) return "已撤销";
  // 合并、改名、忽略候选可以撤销（M7 G）：撤不了是这位艺人之后又有修改（倒序撤销更晚的那些之后就能撤）。
  if (item.type === "artist_merge" || item.type === "artist_rename" || item.type === "artist_alias_add" || item.type === "artist_alias_remove" || item.type === "artist_candidate_ignore") return "之后已有修改";
  // 自动补全的撤销不看专辑是否可见，也不受之后的人工修改影响：撤不了只可能是同一个字段又被更晚的自动整理改写了。
  if (item.type === "release_auto_correction" || item.type === "track_auto_correction") return "之后已被自动整理改写";
  // 曲目的人工修改：撤不了是这首曲目之后又被修改过，或已经不在库里。
  if (item.type === "track_correction") return "此曲目之后已被修改";
  // 外部封面与外部歌词同理：撤不了只可能是它已经不在了（恢复备份后图片文件丢失、被新的一张替换）。
  if (item.type === "release_external_artwork" || item.type === "track_external_lyrics" || item.type === "artist_external_artwork" || item.type === "artist_external_bio") return "已被替换";
  // 外部对应从不被替换：撤不了只可能是其中某一项已经不在（被别的撤销去掉了）。
  if (item.type === "external_link") return "匹配已被修改";
  // 认领的撤销不要求新版本可见（它的目的就是把修改还给旧版本），所以不写“专辑已不可见”：能不能撤销只看之后有没有修改。
  if (item.type === "release_claim") return "之后已有修改";
  // 整张并入：撤不了是被并入的版本之后又被改动，或（自动合并）之后又有人工的归组、认领或合并。
  if (item.type === "release_merge" || item.type === "release_auto_merge") return "之后已有修改";
  // 目标是发行的记录看发行，目标是专辑的记录看专辑：专辑没有可见版本了，就没有可以撤销的东西。
  const target = item.release ?? item.album;
  if (target === null || !target.visible) return "专辑已不可见";
  return "之后已有修改";
}
