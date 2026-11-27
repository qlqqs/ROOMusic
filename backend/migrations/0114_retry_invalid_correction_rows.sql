UPDATE curation_correction_scopes
SET status = 'waiting', attempts = 0, last_error = NULL, next_attempt_at = NULL
WHERE status = 'shelved' AND last_error = 'invalid_row';
