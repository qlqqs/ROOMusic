-- 扫描进度从万分比改为百万分比，历史记录保留原来的百分数。
ALTER TABLE scan_runs
    DROP CONSTRAINT scan_runs_progress_bp_check,
    DROP CONSTRAINT scan_feedback_success_progress_ck;
ALTER TABLE scan_runs RENAME COLUMN progress_bp TO progress_ppm;
UPDATE scan_runs SET progress_ppm = progress_ppm * 100 WHERE progress_ppm IS NOT NULL;
ALTER TABLE scan_runs
    ADD CONSTRAINT scan_runs_progress_ppm_check CHECK (progress_ppm BETWEEN 0 AND 1000000),
    ADD CONSTRAINT scan_feedback_success_progress_ck CHECK (feedback_version IS NULL OR status = 'succeeded' OR progress_ppm < 1000000);
