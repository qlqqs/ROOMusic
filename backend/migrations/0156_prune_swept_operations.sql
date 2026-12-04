-- 清扫和升级共用同一组操作编号，撤销记录可以晚于截止时间。
CREATE FUNCTION curation_prune_swept_operations(cutoff timestamptz)
RETURNS void LANGUAGE sql STRICT AS $$
    WITH original AS MATERIALIZED (
        SELECT id FROM operations WHERE created_at <= cutoff
    ), removed AS MATERIALIZED (
        SELECT id FROM original
        UNION ALL
        SELECT undo.id FROM operations undo JOIN original ON original.id=undo.reverts_operation_id
        WHERE undo.created_at > cutoff
    ), detached_plans AS (
        UPDATE steward_plan_items SET operation_id=NULL
        WHERE operation_id IN (SELECT id FROM removed)
    ), detached_layers AS (
        UPDATE catalog_field_layers SET operation_id=NULL
        WHERE operation_id IN (SELECT id FROM removed)
    ), detached_receipts AS (
        -- 已发出的游标是数组偏移量，保留位置和已经返回的页面。
        UPDATE curation_match_revert_receipts receipt SET match_ids=ARRAY(
            SELECT CASE WHEN removed.id IS NULL THEN entry.id END
            FROM unnest(receipt.match_ids) WITH ORDINALITY entry(id,pos)
            LEFT JOIN removed ON removed.id=entry.id ORDER BY entry.pos
        )
        WHERE EXISTS (SELECT FROM unnest(receipt.match_ids) entry(id) JOIN removed USING (id))
    ), finished_cursors AS (
        UPDATE curation_redo_runs SET reset=reset-'cursor_id'-'cursor_time'
        WHERE (reset->>'cursor_id')::uuid IN (SELECT id FROM removed)
        AND (state<>'running' OR stage<>'reset')
    )
    DELETE FROM operations WHERE id IN (SELECT id FROM removed);
$$;

SELECT curation_prune_swept_operations(max((reset->>'swept_through')::timestamptz))
FROM curation_redo_runs WHERE reset ? 'swept_through';
