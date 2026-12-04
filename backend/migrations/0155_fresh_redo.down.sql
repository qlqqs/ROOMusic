UPDATE curation_redo_runs
SET state='failed', reason='数据库已回退，全新重做已停止', finished_at=clock_timestamp()
WHERE mode='redo_settled' AND state='running';

UPDATE curation_redo_runs r
SET stage=CASE WHEN stage IN ('backup','reset') THEN 'done' ELSE stage END,
    stages=(SELECT coalesce(jsonb_agg(s ORDER BY position),'[]'::jsonb)
            FROM jsonb_array_elements(r.stages) WITH ORDINALITY AS entries(s,position)
            WHERE s->>'name' NOT IN ('backup','reset'))
WHERE mode='redo_settled' AND stages @> '[{"name":"backup"}]';

ALTER TABLE curation_redo_runs
    DROP COLUMN backup_name,
    DROP COLUMN reset,
    DROP CONSTRAINT curation_redo_runs_stage_check,
    ADD CONSTRAINT curation_redo_runs_stage_check CHECK (stage IN ('scan','corrections','query','judgement','done'));
