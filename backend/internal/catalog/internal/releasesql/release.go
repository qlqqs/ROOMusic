package releasesql

const (
	// ReleaseSource 是所有读取投影的 Release 来源：视图 release_effective 在扫描值之上叠加人工修正（迁移 0017），
	// 别名仍叫 releases，所以下面的谓词、投影与 ../../groups.go、../../track_placement.go 里的 releases.* 列都解析到有效值。
	// 没有修正时它与 releases 表的读取结果逐列相同。扫描与身份规划不经过它，仍读写 releases 本表。
	ReleaseSource = `release_effective releases`

	ReleaseVisiblePredicate = `EXISTS (
		SELECT 1
		FROM tracks visible_tracks
		JOIN media visible_media ON visible_media.id = visible_tracks.medium_id
		WHERE visible_media.release_id = releases.id
		  AND visible_tracks.source_status = 'present'
	)`

	// ReleaseAttentionExpression 是“需要关注”：三类待处理问题的数目之和（见 issues.go）。
	ReleaseAttentionExpression = `(` + ReleaseOpenFieldIssues + ` + ` + ReleaseOpenGroupingIssue + ` + ` + ReleaseOpenMissingTracks + `)`

	// 完成且无需写值的范围也经过了模型判断。按发行撤销排除本成员，整批撤销排除整个范围。
	completedCorrectionScope = `EXISTS (
		SELECT FROM curation_correction_scopes s
		WHERE s.release_ids @> ARRAY[releases.id] AND s.status='done'
		  AND NOT EXISTS (SELECT FROM operations undo WHERE undo.reverts_operation_id=s.operation_id)
		  AND NOT EXISTS (SELECT FROM curation_correction_values v WHERE v.operation_id=s.operation_id
		                  AND v.release_id=releases.id AND v.withdrawn_by IS NOT NULL)
	)`

	releaseSummaryIdentityProjection = `releases.id::text,
		releases.title,
		EXISTS (SELECT FROM release_corrections c WHERE c.release_id=releases.id AND c.field='title'),
		` + completedCorrectionScope + `,
		catalog_correction_group_title(releases.group_id),
		NULLIF(BTRIM(releases.edition), ''),
		releases.artist,
		NULLIF(BTRIM(releases.album_artist), ''),
		NULLIF(releases.year, 0),
		NULLIF(BTRIM(releases.source_type), ''),
		NULLIF(BTRIM(releases.media_type), ''),to_jsonb(releases.album_types)`

	releaseSummaryArtworkProjection = `COALESCE(release_artwork.storage_key, release_external_artwork.storage_key),
		COALESCE(release_artwork.mime_type, release_external_artwork.mime_type),
		COALESCE(release_artwork.width, release_external_artwork.width),
		COALESCE(release_artwork.height, release_external_artwork.height)`
)

var ReleaseSummaryProjection = releaseSummaryIdentityProjection + `,
		(SELECT COUNT(DISTINCT present_medium.id)
		 FROM media present_medium
		 JOIN tracks present_track ON present_track.medium_id = present_medium.id
		 WHERE present_medium.release_id = releases.id
		   AND present_track.source_status = 'present'),
		(SELECT COUNT(*)
		 FROM tracks present_track
		 JOIN media present_medium ON present_medium.id = present_track.medium_id
		 WHERE present_medium.release_id = releases.id
		   AND present_track.source_status = 'present'),
		` + ReleaseAttentionExpression + `,` + releaseSummaryArtworkProjection + `,` + releaseSummaryArtistRefsProjection

const (
	ReleaseSummaryArtworkJoin = ` LEFT JOIN release_artworks release_artwork
		ON release_artwork.release_id = releases.id
		LEFT JOIN release_external_artworks release_external_artwork ON release_external_artwork.release_id = releases.id AND release_artwork.release_id IS NULL`

	// ReleaseGroupMemberOrder 是代表版本规则：先是管理员指定的默认版本（release_groups.default_release_id），
	// 再是年份最早（没有年份排最后）、创建时间、ID。第一项只有在默认版本是这个组的可见成员时才会让某一行排到最前：
	// 没有指定、指定的版本不可见或已被移出这个组时，它对所有成员都为真，等于没有指定（静默失效，回来时重新生效），
	// 所以生效条件不需要另写。
	ReleaseGroupMemberOrder = `(releases.id IS DISTINCT FROM (SELECT default_group.default_release_id FROM release_groups default_group WHERE default_group.id = releases.group_id)),
		(NULLIF(releases.year, 0) IS NULL), NULLIF(releases.year, 0), releases.created_at, releases.id`
)

// ScanFieldsJSON 取发行基础表的可修正字段的扫描值。
const ScanFieldsJSON = `jsonb_build_object('title',releases.title,'album_artist',releases.album_artist,'year',releases.year,
    'genre',releases.genres,'album_type',releases.album_types,'label',releases.label,'catalog_number',releases.catalog_number,
    'barcode',releases.barcode,'edition',releases.edition)`
