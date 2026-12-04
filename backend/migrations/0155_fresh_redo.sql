ALTER TABLE curation_redo_runs
    ADD COLUMN backup_name text,
    ADD COLUMN reset jsonb,
    DROP CONSTRAINT curation_redo_runs_stage_check,
    ADD CONSTRAINT curation_redo_runs_stage_check CHECK (stage IN ('backup','reset','scan','corrections','query','judgement','done'));
