package app

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// sharedTable 是一张由多个能力写入的表：owner 负责这张表的规则，writers 是其余写入方及各自的理由。
type sharedTable struct {
	owner   string
	writers map[string]string
}

// removeRootReason 是 catalog/ingest 删除音乐目录时清理引用行的理由，多张表共用。
const removeRootReason = "删除音乐目录时，在删曲目、发行、专辑的同一事务里按临时表 removed_* 清掉指向它们的行（ingest/remove_root_references.go），不留指向已删对象的记录"

// redoPersonalReason 是 curation 全库重做跟随个人数据的理由，多张表共用。
const redoPersonalReason = "全库重做改变专辑或艺人身份后，restoreRedoPersonal 在重做批次的事务里把收藏、评分挪到新身份并递增收藏版本号（curation/redo_personal.go），与身份变化一起提交才不丢个人数据"

// redoSweepReason 是 curation 全库重做清扫治理记录的理由，多张表共用。
const redoSweepReason = "全库重做清扫（curation/redo_sweep.go sweepFreshRedo）先取 governance.LockCatalogWrites，在同一事务里按固定列表清空整理与治理的派生记录，再删掉重做前的操作记录，最后由 governance.RefreshFreshRedoCatalog 重算；这些记录引用要删的操作，必须一起清空"

// claimRevertLinksReason 是 catalog/governance 撤销认领时写回外部对应依赖行的理由，多张表共用。
const claimRevertLinksReason = "认领跳过某条外部对应时，外键级联删掉依赖它的行；撤销认领时在撤销事务里按快照整行写回（governance/claim_link_dependencies.go claimLinkDependencies.restore）"

// layerValuesReason 是 curation 清扫字段层的理由；字段层六张表的写入都经 governance.writeLayerValue。
const layerValuesReason = redoSweepReason + "；字段层平时只经 governance 的 writeLayerValue 写入"

// analysisRebaseReason 是 tagwriteback 改写分析结果来源的理由，三张表共用。
const analysisRebaseReason = "写完标签后在改写 tracks 来源的同一条语句里，把来源大小与修改时间仍对得上旧文件的分析结果改成新值（tagwriteback/rebase.go），音频没变，不必重新分析"

// sharedTables 登记由一个以上能力写入的表。owner 负责这张表，其余写入方各写一条理由；只有一个能力写的表不用登记。
var sharedTables = map[string]sharedTable{
	"artist_assignment_overrides": {owner: "catalog/governance", writers: map[string]string{
		"catalog/ingest": removeRootReason,
		"curation":       redoSweepReason,
	}},
	"artist_candidate_ignores": {owner: "catalog/governance", writers: map[string]string{
		"curation": redoSweepReason,
	}},
	"artist_favorites": {owner: "personal", writers: map[string]string{
		"curation": redoPersonalReason,
	}},
	"artist_manual_aliases": {owner: "catalog/governance", writers: map[string]string{
		"curation": redoSweepReason,
	}},
	"artist_name_bindings": {owner: "catalog/governance", writers: map[string]string{
		"curation": redoSweepReason,
	}},
	"artist_overrides": {owner: "catalog/governance", writers: map[string]string{
		"catalog":  "艺人图收敛旧名字键时把并掉的自动身份写成指向胜出身份的跳转（artistgraph/legacy_keys.go），与名字键改写同一事务",
		"curation": redoSweepReason,
	}},
	"artists": {owner: "catalog", writers: map[string]string{
		"catalog/governance": "拆分艺人时新建身份行，改名、合并、拆分递增 edit_revision（governance/artist_split.go、artist_state.go），与操作记录同一事务",
		"curation":           "写入人工或外部的艺人图片、简介时递增 edit_revision 或 auto_revision，取回新旧版本号作为操作结果（curation/artist_manual.go、artist_media.go）",
	}},
	"artwork_retained": {owner: "curation", writers: map[string]string{
		"catalog/governance": "人工修正替换发行封面时登记旧封面键，撤销前封面文件不被清理（governance/corrections.go），必须与修正操作同一事务",
	}},
	"catalog_projection_phases": {owner: "catalog", writers: map[string]string{
		"catalog/ingest": removeRootReason + "；删掉的待办同时计入所属阶段的完成数，阶段不会一直等最后一批",
	}},
	"catalog_projection_subject_state": {owner: "catalog", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"catalog_projection_work": {owner: "catalog", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"curation_correction_values": {owner: "curation", writers: map[string]string{
		"catalog/governance": "核对问题时把对应的模型修正值标成已核实或待核实，撤销时改回（governance/issue_unverified.go），与核对操作同一事务",
	}},
	"curation_match_names": {owner: "curation", writers: map[string]string{
		"catalog/governance": claimRevertLinksReason,
	}},
	"curation_pending_items": {owner: "curation", writers: map[string]string{
		"catalog/governance": "并入发行后把涉及这两个发行的“可以并入”待处理项标为已解决（governance/release_merge_write.go），与并入同一事务",
	}},
	"curation_redo_runs": {owner: "curation", writers: map[string]string{
		"backup": "恢复备份后直接在恢复出的数据库上把转储时停在备份阶段的重做运行标为取消（backup/restore.go），这时没有整理服务连着这个库",
	}},
	"curation_source_keys": {owner: "curation", writers: map[string]string{
		"plugins": "卸载或重置插件时在同一事务里删掉该插件来源的密钥与设置（plugins/store.go resetSource）",
	}},
	"curation_source_settings": {owner: "curation", writers: map[string]string{
		"plugins": "停用插件时在同一语句里关闭该插件来源的整理开关，卸载或重置时删掉设置（plugins/store.go），整理不再调度已停用的插件",
	}},
	"curation_suppressions": {owner: "curation", writers: map[string]string{
		"catalog/governance": "忽略艺人合并候选时写入 artist_merge 不再提出记录，撤销时删除（governance/artist_candidate_ignore.go、artist_revert.go）；认领把来源发行的不再提出记录移到目标、跳过的删掉，撤销时移回或写回（governance/claim_object_write.go transferClaimRow）；都与操作同一事务",
		"catalog/ingest":     removeRootReason,
	}},
	"curation_work_states": {owner: "curation", writers: map[string]string{
		"catalog/governance": "人工修正改动识别证据后把发行的识别任务重新排队（governance/issue_unverified.go RequeueCorrectionEvidence），与修正同一事务",
		"catalog/ingest":     "删除音乐目录、替换内容已变化的来源时，删掉被删曲目与发行的整理任务（ingest/remove_root_references.go、replaced_sources.go），与删行同一事务",
	}},
	"external_links": {owner: "curation", writers: map[string]string{
		"catalog/governance": "认领把来源发行的外部对应移到目标、跳过的删掉，撤销时移回或写回（governance/claim_object_write.go transferClaimRow）；撤销时还写回被级联删掉的拆分署名艺人对应（claim_link_dependencies.go）；都与认领操作同一事务",
		"catalog/ingest":     "删除音乐目录、替换内容已变化的来源时，删掉被删曲目、发行、专辑的外部对应（ingest/remove_root_references.go、replaced_sources.go），与删行同一事务",
	}},
	"favorite_albums": {owner: "personal", writers: map[string]string{
		"catalog/ingest": removeRootReason,
		"curation":       redoPersonalReason,
	}},
	"favorite_tracks": {owner: "personal", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"library_directory_states": {owner: "library", writers: map[string]string{
		"catalog/ingest": "InvalidateDirectoryStates 在归组变化、并入、全库重做和删除目录后删掉受影响目录的扫描签名，下次扫描重新规划这些目录；哪些目录受影响由 ingest 的归组规则决定（ingest/directory_states.go）",
	}},
	"library_parse_cache": {owner: "library", writers: map[string]string{
		"catalog/ingest": "扫描中发现文件已变化时丢掉它的暂存观察，并在同一语句里删掉它的解析缓存（ingest/held_sources.go DiscardChangedFile）",
		"tagwriteback":   "写完标签后把解析缓存的文件大小和修改时间改成新值（tagwriteback/rebase.go），缓存内容已是写入后的标签，不必重新解析",
	}},
	"listenbrainz_msids": {owner: "scrobbling", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"local_credit_parts": {owner: "curation", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"media": {owner: "catalog/ingest", writers: map[string]string{
		"catalog/governance": "并入发行时把来源发行的碟移到目标发行并记下原位置，撤销时移回（governance/release_merge_write.go、release_merge_revert.go），与并入操作同一事务",
		"curation":           "全库重做清扫时把并入过的碟移回原发行（curation/redo_sweep.go），与清空并入记录同一事务",
	}},
	"operations": {owner: "operations", writers: map[string]string{
		"catalog/governance": "自动字段批量写入在 operations.Run 的事务里补写本次操作的 after_state（governance/auto_batch.go）",
		"curation":           "外部匹配与选定匹配在写入操作的同一事务里补写本次操作的回执、前态与来源（curation/program 的 match_external.go、match_selection.go、match_plugin_selected.go），管家选定匹配补写署名依据（steward_match_write.go）；字段艺人回填在整理读取版本证据的事务里给更早的字段操作回执补上署名依据（field_artist_backfill.go）；这些内容在 operations.Run 写下操作之后才知道",
	}},
	"operations_artist_targets": {owner: "operations", writers: map[string]string{
		"curation": "给操作回执补上署名依据后登记它涉及的艺人，供按艺人查操作记录：管家选定匹配与补写回执同一语句（curation/steward_match_write.go），字段艺人回填是同一事务里紧接的两条语句（field_artist_backfill.go）",
	}},
	"personal_favorite_state": {owner: "personal", writers: map[string]string{
		"catalog/ingest": removeRootReason + "；删了收藏的用户递增收藏版本号",
		"curation":       redoPersonalReason,
	}},
	"personal_playlist_items": {owner: "personal", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"personal_playlist_undo": {owner: "personal", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"personal_playlists": {owner: "personal", writers: map[string]string{
		"catalog/ingest": removeRootReason + "；删了条目的歌单同步更新首数与版本号",
		"recommend":      "删掉系统生成的每日推荐歌单（recommend/service.go、scheduler.go）：关闭每日推荐时与改推荐设置同一事务，声音分析不可用时在锁住推荐设置的事务里删，账号不再活跃时单独一条语句删，当天首次生成没有候选曲目时在读写当天推荐的事务里删",
	}},
	"play_history": {owner: "listening", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"rating_albums": {owner: "personal", writers: map[string]string{
		"catalog/ingest": removeRootReason,
		"curation":       redoPersonalReason,
	}},
	"rating_artists": {owner: "personal", writers: map[string]string{
		"curation": redoPersonalReason,
	}},
	"rating_tracks": {owner: "personal", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"release_corrections": {owner: "catalog/governance", writers: map[string]string{
		"curation": layerValuesReason,
	}},
	"release_external_values": {owner: "catalog/governance", writers: map[string]string{
		"curation": layerValuesReason,
	}},
	"release_groups": {owner: "catalog/ingest", writers: map[string]string{
		"catalog/governance": "人工归组、认领拆出时新建专辑，设定默认版本并递增专辑 edit_revision（governance/group_change.go、claim.go、group_default.go），人工归组与这个版本号归治理维护",
		"curation":           "全库重做清扫时清空默认版本并恢复扫描时的初始专辑（curation/redo_sweep.go），与清空治理记录同一事务",
	}},
	"release_issue_reviews": {owner: "catalog/governance", writers: map[string]string{
		"curation": redoSweepReason,
	}},
	"release_match_credit_parts": {owner: "curation", writers: map[string]string{
		"catalog":            "艺人图刷新署名事实时，扫描全文或字段层变化就撤下过期的匹配署名依据（artistgraph/facts.go），与署名重算同一事务",
		"catalog/governance": claimRevertLinksReason,
	}},
	"release_merges": {owner: "catalog/governance", writers: map[string]string{
		"catalog/ingest": "删除音乐目录时先把涉及被删发行的并入碟移回原发行，再删掉并入记录（ingest/remove_root.go），与删发行同一事务",
		"curation":       redoSweepReason,
	}},
	"release_unscoped_model_values": {owner: "catalog/governance", writers: map[string]string{
		"curation": layerValuesReason,
	}},
	"releases": {owner: "catalog/ingest", writers: map[string]string{
		"catalog/governance": "人工修正、归组、认领、核对、并入及其撤销递增 edit_revision 或改 group_id，自动字段层递增 auto_revision；这两个版本号和人工归组归治理维护",
		"curation":           "全库重做清扫时恢复初始归组（curation/redo_sweep.go），撤下过期专辑介绍时递增 auto_revision（curation/release_description.go）",
	}},
	"scan_diagnostics": {owner: "library", writers: map[string]string{
		"catalog/ingest": "替换内容已变化的来源时，在扫描写入的事务里记一条 content_replaced 诊断（ingest/replaced_sources.go）；删除音乐目录时，在删目录的事务里清掉该目录的诊断（ingest/remove_root_references.go）",
	}},
	"scan_held_sources": {owner: "catalog/ingest", writers: map[string]string{
		"library": "解析 CUE 时把它引用的整轨文件登记为暂缓，并在同一语句里丢掉这些文件的单独观察（library/scan_pipeline.go holdCueParents）",
	}},
	"scan_observations": {owner: "catalog/ingest", writers: map[string]string{
		"library": "解析 CUE 时丢掉被它引用的整轨文件的单独观察，与登记暂缓同一语句（library/scan_pipeline.go holdCueParents）",
	}},
	"scrobble_love_queue": {owner: "scrobbling", writers: map[string]string{
		"catalog/ingest": removeRootReason + "；删收藏的触发器会再写这个队列，所以放在删收藏之后",
	}},
	"scrobble_remote_loves": {owner: "scrobbling", writers: map[string]string{
		"catalog/ingest": removeRootReason,
	}},
	"subsonic_jukebox_settings": {owner: "subsonic", writers: map[string]string{
		"zones": "合并 Sonos 的重复播放区时把点唱机改指保留的播放区（zones/sonos_merge.go），与归档旧播放区同一事务",
	}},
	"tag_writeback_baselines": {owner: "tagwriteback", writers: map[string]string{
		"library": "扫描发现写过标签的文件被外部改动时，每攒一批在一条语句里删掉基线（library/writeback.go flushWritebackChanges）；文件已消失的，在扫描收尾标记缺失的事务里删掉（cleanupMissingWritebacks）",
	}},
	"tag_writeback_files": {owner: "tagwriteback", writers: map[string]string{
		"library": "扫描发现写过标签的文件消失或被外部改动时把写入记录标成已取代（library/writeback.go），两处都与删基线同一语句",
	}},
	"tag_writeback_runs": {owner: "tagwriteback", writers: map[string]string{
		"backup": "恢复备份后直接在恢复出的数据库上把转储时还在运行的写标签任务标为取消（backup/restore.go），这时没有写标签服务连着这个库",
	}},
	"track_acoustic_fingerprints": {owner: "catalog", writers: map[string]string{
		"tagwriteback": analysisRebaseReason,
	}},
	"track_analyses": {owner: "catalog", writers: map[string]string{
		"tagwriteback": analysisRebaseReason,
	}},
	"track_corrections": {owner: "catalog/governance", writers: map[string]string{
		"curation": layerValuesReason,
	}},
	"track_embeddings": {owner: "catalog", writers: map[string]string{
		"tagwriteback": analysisRebaseReason,
	}},
	"track_external_values": {owner: "catalog/governance", writers: map[string]string{
		"curation": layerValuesReason,
	}},
	"track_unscoped_model_values": {owner: "catalog/governance", writers: map[string]string{
		"curation": layerValuesReason,
	}},
	"tracks": {owner: "catalog/ingest", writers: map[string]string{
		"catalog":            "艺人图恢复显示署名后回写 tracks.artist（artistgraph/facts.go），与署名重算同一事务",
		"catalog/governance": "认领和曲目修正递增曲目 edit_revision（governance/claim_object_write.go、track_corrections.go），这个版本号归治理维护",
		"library":            "增量扫描跳过签名未变的目录时刷新其中曲目的 observed_at（library/scan_dir_states.go），把成员确认扩大到整根",
		"tagwriteback":       "写完标签后把曲目来源大小与修改时间改成新值（tagwriteback/rebase.go），扫描不把它当作外部改动",
	}},
}

// dynamicWrite 是一处拼表名的写语句登记：写到的表与理由。temporary 表示写的是同一流程建的临时表，不参加归属核对。
type dynamicWrite struct {
	tables    []string
	reason    string
	temporary bool
}

// dynamicTableWrites 登记表名靠拼接或 %s 得到的写语句，按“包.函数”记写到哪些表和理由；这些表与其他写语句一起核对归属。
var dynamicTableWrites = map[string]dynamicWrite{
	"catalog/governance.claimLinkDependencies.restore": {
		tables: []string{"external_links", "release_match_credit_parts", "curation_match_names"},
		reason: "认领撤销时把迁走的外部对应、匹配署名依据和匹配名字按快照整行写回，三张表共用一段 jsonb_populate_recordset 插入，表名来自函数内的固定列表",
	},
	"catalog/governance.transferClaimRow": {
		tables: []string{"external_links", "curation_suppressions"},
		reason: "认领把来源发行的外部对应和不再提出记录移到目标并可撤销，两张表的移动、复制、删除共用一段整行比对的写法，表名由同文件两处固定调用给出",
	},
	"catalog/governance.writeLayerValue": {
		tables: []string{"release_corrections", "track_corrections", "release_external_values", "track_external_values", "release_unscoped_model_values", "track_unscoped_model_values"},
		reason: "字段层写入按对象与层选表，六张表结构相同，表名由 LayerField.table 的固定分支给出",
	},
	"catalog/ingest.persistChildRows": {
		tables: []string{"track_observations", "track_identifiers", "track_file_ids", "track_credits", "artist_tag_evidence"},
		reason: "扫描写曲目子表共用先删后插的比对写法，表名由同文件五处固定调用给出",
	},
	"catalog/ingest.snapshotFeedbackGraph": {
		tables:    []string{"scan_feedback_before", "scan_feedback_after"},
		reason:    "扫描反馈把写入前后的发行图快照分别写进结构相同的两张临时表（同文件 CREATE TEMP TABLE），表名按 after 二选一",
		temporary: true,
	},
	"curation.RedoRunner.sweepFreshRedo": {
		tables: []string{
			"curation_verification_decisions", "curation_model_exceptions", "curation_artist_credit_proposals",
			"curation_match_names", "curation_pending_items", "curation_artist_negative_pairs",
			"curation_match_dismissals", "curation_release_match_results", "curation_suppressions", "artist_candidate_ignores",
			"release_match_credit_parts", "local_credit_parts", "external_links",
			"curation_correction_values", "curation_correction_scopes", "release_unscoped_model_values", "track_unscoped_model_values",
			"release_external_values", "track_external_values", "release_corrections", "track_corrections",
			"artist_assignment_overrides", "artist_name_bindings", "artist_manual_aliases", "artist_overrides",
			"release_external_descriptions", "release_manual_descriptions",
			"release_external_artworks", "track_external_lyrics", "artist_external_artworks", "artist_external_bios",
			"artist_manual_artworks", "artist_manual_bios", "artwork_retained", "release_issue_reviews",
			"local_model_groupings", "release_merges", "curation_album_type_groups", "curation_patrol_inputs", "curation_patrol_names",
		},
		reason: "全库重做清扫在一个事务里按函数内的固定列表逐表 DELETE FROM，先清依赖操作记录的表，再删旧操作",
	},
	"curation.artistMediaWrite.removeLowerRank": {
		tables: []string{"artist_external_artworks", "artist_external_bios"},
		reason: "写入艺人外部图片或简介时删掉同一艺人家族里来源等级更低的旧值，表名取自 artistMediaKind",
	},
	"curation.clearUnlinkedMedia": {
		tables: []string{"artist_external_artworks", "artist_external_bios"},
		reason: "艺人外部对应变化后删掉依据已不成立的外部图片与简介，表名由两处固定调用给出",
	},
	"curation.manualMediaKind.replace": {
		tables: []string{"artist_manual_artworks", "artist_manual_bios"},
		reason: "人工艺人图片与简介的清除共用一段写法，表名取自 manualMediaKind",
	},
	"curation.mediaKey.removeExternal": {
		tables: []string{"release_external_artworks", "track_external_lyrics", "release_external_descriptions", "artist_external_artworks", "artist_external_bios"},
		reason: "撤销外部图片、歌词、介绍与艺人简介时删除本次操作写入的行，表名取自 externalKind 与 artistMediaKind",
	},
	"curation.restoreArtistMedia": {
		tables: []string{"artist_external_artworks", "artist_external_bios"},
		reason: "撤销艺人外部对应时把清掉的外部图片与简介按快照写回，表名由两处固定调用给出",
	},
	"personal.Service.SetFavorite": {
		tables: []string{"favorite_tracks", "favorite_albums"},
		reason: "取消曲目或专辑收藏，两张表结构对称，表名由 relationForFavorite 给出",
	},
	"personal.Service.SetFavorites": {
		tables: []string{"favorite_tracks", "favorite_albums"},
		reason: "批量取消曲目或专辑收藏，表名由 relationForFavorite 给出",
	},
	"personal.writeMediaRating": {
		tables: []string{"rating_tracks", "rating_albums"},
		reason: "曲目与专辑评分共用清除与写入的写法，表名在函数开头按类型二选一",
	},
	"scrobbling.Sender.sendPersonal": {
		tables: []string{"scrobble_love_queue", "scrobble_playlist_queue"},
		reason: "收藏同步与歌单同步两个发送队列共用出队、删除与重试，表名在函数开头二选一",
	},
	"tagwriteback.rebase": {
		tables: []string{"track_analyses", "track_embeddings", "track_acoustic_fingerprints"},
		reason: "写完标签后在一条语句里按同一条件把三张分析结果表的来源大小与修改时间改成新值，免得重新分析",
	},
}

// tableWrite 是源码里的一处写表语句。
type tableWrite struct {
	table      string // 表名；dynamic 时为空
	dynamic    bool
	capability string
	function   string // 包.函数
	position   string // 相对 backend 的文件:行
}

// TestTableOwnership 核对每张表由哪些能力直接写：共写的表必须登记在 sharedTables，拼表名的写语句必须登记在 dynamicTableWrites。
func TestTableOwnership(t *testing.T) {
	backend := filepath.Join("..", "..")
	tables := migrationTables(t, filepath.Join(backend, "migrations"))
	writes := sourceTableWrites(t)

	byTable := map[string]map[string][]tableWrite{}
	add := func(write tableWrite) {
		if byTable[write.table] == nil {
			byTable[write.table] = map[string][]tableWrite{}
		}
		byTable[write.table][write.capability] = append(byTable[write.table][write.capability], write)
	}
	dynamic := map[string][]tableWrite{}
	for _, write := range writes {
		if write.dynamic {
			dynamic[write.function] = append(dynamic[write.function], write)
		} else if tables[write.table] {
			add(write)
		}
	}

	for _, function := range sortedKeys(dynamic) {
		registered, ok := dynamicTableWrites[function]
		if !ok {
			var positions []string
			for _, write := range dynamic[function] {
				positions = append(positions, write.position)
			}
			t.Errorf("%s 的写语句看不出表名（%s）：表名靠拼接、%%s 得到，或写法本测试不认识。处理：改成写死表名的语句；确有必要拼表名，在 dynamicTableWrites 登记 %q，写明写哪些表、为什么拼表名。",
				function, strings.Join(positions, "、"), function)
			continue
		}
		if registered.temporary {
			continue
		}
		for _, table := range registered.tables {
			if !tables[table] {
				t.Errorf("dynamicTableWrites[%q] 登记的表 %s 在迁移里不存在：改成实际写到的表名。", function, table)
				continue
			}
			for _, write := range dynamic[function] {
				write.table, write.dynamic = table, false
				add(write)
			}
		}
	}
	for _, function := range sortedKeys(dynamicTableWrites) {
		registered := dynamicTableWrites[function]
		if strings.TrimSpace(registered.reason) == "" || len(registered.tables) == 0 {
			t.Errorf("dynamicTableWrites[%q] 要写明写到的表和理由。", function)
		}
		if _, ok := dynamic[function]; !ok {
			t.Errorf("dynamicTableWrites 登记的 %s 已经没有拼表名的写语句：从名单里删掉。", function)
		}
	}

	for _, table := range sortedKeys(byTable) {
		writers := byTable[table]
		registered, ok := sharedTables[table]
		if !ok {
			if len(writers) > 1 {
				t.Errorf("表 %s 由 %d 个能力写入，没有登记：\n%s处理：优先改由负责这张表的能力提供写入函数，其余能力调用它；确有必要在同一事务里直接写，在 sharedTables 登记 owner，并为其余每个写入方写一句理由。",
					table, len(writers), describeWriters(writers))
			}
			continue
		}
		expected := map[string]bool{registered.owner: true}
		for writer, reason := range registered.writers {
			expected[writer] = true
			if strings.TrimSpace(reason) == "" {
				t.Errorf("sharedTables[%q] 的写入方 %s 没有写理由。", table, writer)
			}
		}
		for _, writer := range sortedKeys(writers) {
			if !expected[writer] {
				t.Errorf("表 %s 归 %s 负责，%s 新增了直接写入：\n%s处理：优先改由 %s 提供写入函数；确有必要在同一事务里直接写，在 sharedTables[%q].writers 登记 %s 并写明理由。",
					table, registered.owner, writer, describeWriters(map[string][]tableWrite{writer: writers[writer]}), registered.owner, table, writer)
			}
		}
		for _, writer := range sortedKeys(expected) {
			if _, writes := writers[writer]; !writes {
				t.Errorf("sharedTables[%q] 登记了 %s，但它已经不写这张表：从名单里删掉这一条（只剩一个写入方时删掉整张表）。", table, writer)
			}
		}
	}
	for _, table := range sortedKeys(sharedTables) {
		if !tables[table] {
			t.Errorf("sharedTables 登记的表 %s 在迁移里已经不存在：从名单里删掉。", table)
		} else if _, written := byTable[table]; !written {
			t.Errorf("sharedTables 登记的表 %s 已经没有代码直接写：从名单里删掉。", table)
		}
	}
}

func describeWriters(writers map[string][]tableWrite) string {
	var text strings.Builder
	for _, capability := range sortedKeys(writers) {
		var positions []string
		for _, write := range writers[capability] {
			positions = append(positions, write.position)
		}
		fmt.Fprintf(&text, "  %s：%s\n", capability, strings.Join(positions, "、"))
	}
	return text.String()
}

var migrationTableStatement = regexp.MustCompile(`(?is)\bCREATE\s+(?:UNLOGGED\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-z_][a-z0-9_.]*)` +
	`|\bDROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?([a-z_][a-z0-9_.]*(?:\s*,\s*[a-z_][a-z0-9_.]*)*)` +
	`|\bALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?([a-z_][a-z0-9_.]*)\s+RENAME\s+TO\s+([a-z_][a-z0-9_]*)`)

var sqlComment = regexp.MustCompile(`(?s)--[^\n]*|/\*.*?\*/`)

// readMigrations 按迁移顺序读出全部升级迁移（跳过 .down.sql），去掉注释后用分号连成一段文本。
func readMigrations(directory string) (string, error) {
	names, err := filepath.Glob(filepath.Join(directory, "*.sql"))
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	var text strings.Builder
	for _, name := range names {
		if strings.HasSuffix(name, ".down.sql") {
			continue
		}
		content, err := os.ReadFile(name)
		if err != nil {
			return "", err
		}
		text.WriteString(sqlComment.ReplaceAllString(string(content), " "))
		text.WriteString(";\n")
	}
	return text.String(), nil
}

// migrationTables 按迁移顺序得到现存的表：处理建表、删表与改名，不含临时表。
func migrationTables(t *testing.T, directory string) map[string]bool {
	t.Helper()
	content, err := readMigrations(directory)
	if err != nil {
		t.Fatalf("读取迁移：%v", err)
	}
	tables := map[string]bool{}
	for _, match := range migrationTableStatement.FindAllStringSubmatch(content, -1) {
		switch {
		case match[1] != "":
			tables[tableName(match[1])] = true
		case match[2] != "":
			for _, dropped := range strings.Split(match[2], ",") {
				delete(tables, tableName(dropped))
			}
		case match[3] != "":
			delete(tables, tableName(match[3]))
			tables[tableName(match[4])] = true
		}
	}
	if len(tables) == 0 {
		t.Fatal("迁移里没有找到任何表")
	}
	return tables
}

// tableName 去掉空白与 public. 等模式前缀并转成小写。
func tableName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		name = name[dot+1:]
	}
	return name
}

// backendSource 是解析过的一个非测试 Go 文件。
type backendSource struct {
	relative string // 相对 backend 的路径
	file     *ast.File
}

// parsedBackend 是 internal 与 cmd 下全部非测试 Go 源码，整个测试进程只解析一遍。
type parsedBackend struct {
	fileSet *token.FileSet
	files   []backendSource
}

var (
	backendSourcesOnce sync.Once
	backendSourcesData parsedBackend
	backendSourcesErr  error
)

// backendSources 读取并解析 internal 与 cmd 下非测试的 Go 源码（跳过测试数据与测试辅助目录），结果在测试之间共用。
func backendSources(t *testing.T) parsedBackend {
	t.Helper()
	backendSourcesOnce.Do(func() {
		backend := filepath.Join("..", "..")
		backendSourcesData.fileSet = token.NewFileSet()
		for _, top := range []string{"internal", "cmd"} {
			err := filepath.WalkDir(filepath.Join(backend, top), func(path string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if entry.IsDir() {
					switch entry.Name() {
					case "testdata", "testsupport", "upstreammock":
						return filepath.SkipDir
					}
					return nil
				}
				if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return nil
				}
				relative, err := filepath.Rel(backend, path)
				if err != nil {
					return err
				}
				relative = filepath.ToSlash(relative)
				source, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				file, err := parser.ParseFile(backendSourcesData.fileSet, relative, source, parser.SkipObjectResolution)
				if err != nil {
					return err
				}
				backendSourcesData.files = append(backendSourcesData.files, backendSource{relative: relative, file: file})
				return nil
			})
			if err != nil {
				backendSourcesErr = fmt.Errorf("读取 %s 源码：%w", top, err)
				return
			}
		}
	})
	if backendSourcesErr != nil {
		t.Fatal(backendSourcesErr)
	}
	return backendSourcesData
}

// sourceTableWrites 找出 internal 与 cmd 下非测试 Go 源码字符串常量里的写表语句。
func sourceTableWrites(t *testing.T) []tableWrite {
	t.Helper()
	sources := backendSources(t)
	var writes []tableWrite
	for _, source := range sources.files {
		writes = append(writes, goFileTableWrites(sources.fileSet, source.relative, source.file)...)
	}
	return writes
}

// writeCapability 把相对 backend 的源码目录归到能力：internal 下第一级目录，catalog/ingest、catalog/governance 单列；cmd 下按命令。
func writeCapability(directory string) (capability, pkg string) {
	parts := strings.Split(directory, "/")
	if parts[0] == "cmd" {
		return directory, directory
	}
	pkg = strings.Join(parts[1:], "/")
	if len(parts) > 2 && parts[1] == "catalog" && (parts[2] == "ingest" || parts[2] == "governance") {
		return parts[1] + "/" + parts[2], pkg
	}
	return parts[1], pkg
}

// goSourceTableWrites 解析一个 Go 文件，找出其中的写表语句。
func goSourceTableWrites(relative string, source []byte) ([]tableWrite, error) {
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, relative, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	return goFileTableWrites(fileSet, relative, file), nil
}

// goFileTableWrites 按语法树取字符串常量（相邻常量的 + 拼接先折叠），找出其中的写表语句。
func goFileTableWrites(fileSet *token.FileSet, relative string, file *ast.File) []tableWrite {
	capability, pkg := writeCapability(pathDir(relative))
	var writes []tableWrite
	for _, declaration := range file.Decls {
		function := pkg + "." + declarationName(declaration)
		eachStringConcat(declaration, func(parts []stringPart) {
			for _, statement := range sqlWriteStatements(joinParts(parts)) {
				position := fmt.Sprintf("%s:%d", relative, lineOf(fileSet, parts, statement.offset))
				for _, table := range statement.tables {
					writes = append(writes, tableWrite{table: table, capability: capability, function: function, position: position})
				}
				if statement.dynamic {
					writes = append(writes, tableWrite{dynamic: true, capability: capability, function: function, position: position})
				}
			}
		})
	}
	return writes
}

// eachStringConcat 找出 node 里的字符串常量与 + 拼接，相邻常量先折叠成一段，对含常量的每段调用 visit；
// 拼接里不是常量的部分（函数调用等）继续往里找。
func eachStringConcat(node ast.Node, visit func(parts []stringPart)) {
	var inspect func(ast.Node) bool
	inspect = func(node ast.Node) bool {
		switch expression := node.(type) {
		case *ast.BinaryExpr:
			if expression.Op != token.ADD {
				return true
			}
		case *ast.BasicLit:
			if expression.Kind != token.STRING {
				return true
			}
		default:
			return true
		}
		parts := flattenConcat(node.(ast.Expr), nil)
		if slices.ContainsFunc(parts, func(part stringPart) bool { return part.literal != nil }) {
			visit(parts)
		}
		for _, part := range parts {
			if part.expression != nil {
				ast.Inspect(part.expression, inspect)
			}
		}
		return false
	}
	ast.Inspect(node, inspect)
}

func pathDir(relative string) string {
	if slash := strings.LastIndexByte(relative, '/'); slash >= 0 {
		return relative[:slash]
	}
	return "."
}

// declarationName 给出顶层声明的名字：函数带接收者类型，变量与常量取第一个名字。
func declarationName(declaration ast.Decl) string {
	switch declaration := declaration.(type) {
	case *ast.FuncDecl:
		if declaration.Recv != nil && len(declaration.Recv.List) == 1 {
			receiver := declaration.Recv.List[0].Type
			if star, ok := receiver.(*ast.StarExpr); ok {
				receiver = star.X
			}
			if index, ok := receiver.(*ast.IndexExpr); ok {
				receiver = index.X
			}
			if ident, ok := receiver.(*ast.Ident); ok {
				return ident.Name + "." + declaration.Name.Name
			}
		}
		return declaration.Name.Name
	case *ast.GenDecl:
		for _, spec := range declaration.Specs {
			if value, ok := spec.(*ast.ValueSpec); ok && len(value.Names) > 0 {
				return value.Names[0].Name
			}
		}
	}
	return "_"
}

// stringPart 是拼接里的一段：字符串常量给出内容，其余表达式用 dynamicMarker 占位。
type stringPart struct {
	text       string
	literal    *ast.BasicLit
	expression ast.Expr // 不是常量时的原表达式
}

const dynamicMarker = "\x00"

func flattenConcat(expression ast.Expr, parts []stringPart) []stringPart {
	switch expression := expression.(type) {
	case *ast.BinaryExpr:
		if expression.Op == token.ADD {
			parts = flattenConcat(expression.X, parts)
			return flattenConcat(expression.Y, parts)
		}
	case *ast.ParenExpr:
		return flattenConcat(expression.X, parts)
	case *ast.BasicLit:
		if expression.Kind == token.STRING {
			if value, err := strconv.Unquote(expression.Value); err == nil {
				return append(parts, stringPart{text: value, literal: expression})
			}
		}
	}
	return append(parts, stringPart{text: dynamicMarker, expression: expression})
}

func joinParts(parts []stringPart) string {
	var text strings.Builder
	for _, part := range parts {
		text.WriteString(part.text)
	}
	return text.String()
}

// lineOf 把拼接后文本里的偏移换回源码行号。
func lineOf(fileSet *token.FileSet, parts []stringPart, offset int) int {
	line := 0
	for _, part := range parts {
		if offset < len(part.text) {
			if part.literal == nil {
				return line
			}
			line = fileSet.Position(part.literal.Pos()).Line
			if strings.HasPrefix(part.literal.Value, "`") {
				line += strings.Count(part.text[:offset], "\n")
			}
			return line
		}
		offset -= len(part.text)
		if part.literal != nil {
			line = fileSet.Position(part.literal.End()).Line
		}
	}
	return line
}

// sqlWrite 是一条写语句：写到的表，或表名不确定（dynamic）。
type sqlWrite struct {
	offset  int
	tables  []string
	dynamic bool
}

// 只认大写关键字，界面文字里的“Update tracks”不算。表名位置是占位符、%（格式化动词）或文本结尾时表名不确定。
var sqlWriteKeyword = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])(INSERT\s+INTO|DELETE\s+FROM|MERGE\s+INTO|TRUNCATE(?:\s+TABLE)?|UPDATE)(?:\s+ONLY)?(?:\s+|$|` + dynamicMarker + `)`)

var sqlTableTarget = regexp.MustCompile(`^(?:` + dynamicMarker + `|%|$|([A-Za-z_][A-Za-z0-9_.]*))`)

var sqlTruncateMore = regexp.MustCompile(`^\s*\*?\s*,\s*(?:ONLY\s+)?(?:` + dynamicMarker + `|%|([A-Za-z_][A-Za-z0-9_.]*))`)

// 这些词后面的 UPDATE 不是写语句：FOR UPDATE、FOR NO KEY UPDATE、ON CONFLICT … DO UPDATE、ON UPDATE。
var updateNotStatement = regexp.MustCompile(`\b(?:FOR|KEY|DO|ON)\s+$`)

func sqlWriteStatements(text string) []sqlWrite {
	var statements []sqlWrite
	for _, match := range sqlWriteKeyword.FindAllStringSubmatchIndex(text, -1) {
		keyword := text[match[2]:match[3]]
		if keyword == "UPDATE" && updateNotStatement.MatchString(text[:match[2]]) {
			continue
		}
		rest := text[match[1]:]
		if strings.HasSuffix(text[:match[1]], dynamicMarker) {
			rest = dynamicMarker + rest
		}
		statement := sqlWrite{offset: match[2]}
		target := sqlTableTarget.FindStringSubmatchIndex(rest)
		switch {
		case target == nil || target[2] < 0:
			// 表名位置是占位符、格式化动词、引号或其他文字时都看不出表名。
			statement.dynamic = true
		default:
			statement.tables = append(statement.tables, tableName(rest[target[2]:target[3]]))
		}
		if target != nil && strings.HasPrefix(keyword, "TRUNCATE") {
			rest = rest[target[1]:]
			for more := sqlTruncateMore.FindStringSubmatchIndex(rest); more != nil; more = sqlTruncateMore.FindStringSubmatchIndex(rest) {
				if more[2] < 0 {
					statement.dynamic = true
				} else {
					statement.tables = append(statement.tables, tableName(rest[more[2]:more[3]]))
				}
				rest = rest[more[1]:]
			}
		}
		statements = append(statements, statement)
	}
	return statements
}

func TestTableOwnershipParsesWrites(t *testing.T) {
	for _, tc := range []struct {
		name, expression string
		want             []string // 表名；拼表名记作 "?"
	}{
		{"相邻常量拼接先折叠", `"INSERT INTO " + "tracks(id) VALUES($1)"`, []string{"tracks"}},
		{"拼表名", `"DELETE FROM " + table + " WHERE id=$1"`, []string{"?"}},
		{"格式化表名", `fmt.Sprintf("UPDATE %s SET x=1", table)`, []string{"?"}},
		{"拼接里的调用参数也检查", `prefix + fmt.Sprintf("UPDATE %s SET x=1", table)`, []string{"?"}},
		{"UPDATE ONLY", `"UPDATE ONLY releases SET x=1"`, []string{"releases"}},
		{"模式前缀", `"UPDATE public.tracks SET x=1"`, []string{"tracks"}},
		{"TRUNCATE 多张表", `"TRUNCATE TABLE ONLY media, tracks"`, []string{"media", "tracks"}},
		{"冲突更新不算另一张表", `"INSERT INTO media(id) VALUES($1) ON CONFLICT (id) DO UPDATE SET x=1"`, []string{"media"}},
		{"行锁不算", `"SELECT id FROM tracks FOR UPDATE"`, nil},
		{"界面文字不算", `i18n.T("更新曲目", "Update tracks")`, nil},
		{"小写不算", `"delete from tracks"`, nil},
		{"表名加引号看不出表名", `"INSERT INTO \"users\"(id) VALUES($1)"`, []string{"?"}},
		{"关键字后是文字时看不出表名", `errors.New("UPDATE 没有返回行")`, []string{"?"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "package sample\n\nfunc write() { use(" + tc.expression + ") }\n"
			writes, err := goSourceTableWrites("internal/sample/write.go", []byte(source))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, write := range writes {
				if write.dynamic {
					got = append(got, "?")
				} else {
					got = append(got, write.table)
				}
				if write.function != "sample.write" || write.position != "internal/sample/write.go:3" {
					t.Errorf("位置 %s %s", write.function, write.position)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("得到 %v，应为 %v", got, tc.want)
			}
		})
	}
}
