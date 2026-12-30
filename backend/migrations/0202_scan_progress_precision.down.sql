-- 回退到万分比，向下取整舍去新增的两位小数。
ALTER TABLE scan_runs
    DROP CONSTRAINT scan_runs_progress_ppm_check,
    DROP CONSTRAINT scan_feedback_success_progress_ck;
ALTER TABLE scan_runs RENAME COLUMN progress_ppm TO progress_bp;
UPDATE scan_runs SET progress_bp = progress_bp / 100 WHERE progress_bp IS NOT NULL;
ALTER TABLE scan_runs
    ADD CONSTRAINT scan_runs_progress_bp_check CHECK (progress_bp BETWEEN 0 AND 10000),
    ADD CONSTRAINT scan_feedback_success_progress_ck CHECK (feedback_version IS NULL OR status = 'succeeded' OR progress_bp < 10000);
