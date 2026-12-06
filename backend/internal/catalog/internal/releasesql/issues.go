package releasesql

// AttentionCounts 的六列按字段、归组、缺失排列，先待处理再已核对。
const AttentionCounts = `count(*) FILTER (WHERE a.kind NOT IN ('missing','grouping','artwork_unselected','artwork_missing','unidentified','correction_shelved') AND NOT a.reviewed) AS open_fields,
 count(*) FILTER (WHERE a.kind='grouping' AND NOT a.reviewed) AS open_grouping,
 count(*) FILTER (WHERE a.kind='missing' AND NOT a.reviewed) AS open_missing,
 count(*) FILTER (WHERE a.kind NOT IN ('missing','grouping','artwork_unselected','artwork_missing','unidentified','correction_shelved') AND a.reviewed) AS reviewed_fields,
 count(*) FILTER (WHERE a.kind='grouping' AND a.reviewed) AS reviewed_grouping,
 count(*) FILTER (WHERE a.kind='missing' AND a.reviewed) AS reviewed_missing`

const attentionRows = " FROM catalog_attention_reviews a WHERE a.release_id=releases.id"
const ReleaseOpenMissingTracks = "(SELECT count(*)" + attentionRows + " AND kind='missing' AND NOT reviewed)"
