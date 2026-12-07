CREATE VIEW users_masked AS
SELECT id,
       username,
       COALESCE(password_hash <> '', false) AS password_hash_present,
       created_at,
       role,
       disabled_at,
       locale
FROM users;

CREATE VIEW sessions_masked AS
SELECT COALESCE(octet_length(token_hash) > 0, false) AS token_hash_present,
       user_id,
       expires_at,
       revoked_at
FROM sessions;

CREATE VIEW steward_access_tokens_masked AS
SELECT id,
       user_id,
       name,
       scope,
       COALESCE(octet_length(token_hash) > 0, false) AS token_hash_present,
       token_tail,
       created_at,
       expires_at,
       last_used_at,
       revoked_at
FROM steward_access_tokens;

CREATE VIEW steward_user_settings_masked AS
SELECT user_id,
       endpoint,
       COALESCE(octet_length(key_ciphertext) > 0, false) AS key_ciphertext_present,
       key_last_four,
       protocol,
       model,
       display_name,
       probe_result,
       probed_at,
       overrides,
       updated_at,
       review_model,
       search_source,
       searxng_url,
       COALESCE(octet_length(search_key_ciphertext) > 0, false) AS search_key_ciphertext_present,
       search_key_last_four,
       default_mode,
       reasoning_effort
FROM steward_user_settings;

CREATE VIEW curation_source_keys_masked AS
SELECT source,
       name,
       COALESCE(octet_length(ciphertext) > 0, false) AS ciphertext_present,
       last_four,
       status,
       updated_by,
       updated_at
FROM curation_source_keys;

CREATE VIEW subsonic_api_keys_masked AS
SELECT id,
       user_id,
       name,
       COALESCE(octet_length(digest) > 0, false) AS digest_present,
       COALESCE(octet_length(ciphertext) > 0, false) AS ciphertext_present,
       created_at,
       last_used_at
FROM subsonic_api_keys;

CREATE VIEW subsonic_credentials_masked AS
SELECT user_id,
       COALESCE(octet_length(sealed) > 0, false) AS sealed_present,
       updated_at
FROM subsonic_credentials;

CREATE VIEW airplay_pairings_masked AS
SELECT udn,
       COALESCE(octet_length(credentials_ciphertext) > 0, false) AS credentials_ciphertext_present
FROM airplay_pairings;

CREATE VIEW scrobble_accounts_masked AS
SELECT id,
       user_id,
       service,
       COALESCE(octet_length(credential) > 0, false) AS credential_present,
       base_url,
       remote_username,
       state,
       connected_at,
       last_sent_at,
       last_error,
       playlists_public,
       next_attempt_at
FROM scrobble_accounts;

CREATE VIEW scrobble_lastfm_settings_masked AS
SELECT singleton,
       COALESCE(octet_length(custom_key) > 0, false) AS custom_key_present,
       COALESCE(octet_length(custom_secret) > 0, false) AS custom_secret_present
FROM scrobble_lastfm_settings;

CREATE VIEW scrobble_receipts_masked AS
SELECT user_id,
       request_key,
       COALESCE(octet_length(signature) > 0, false) AS signature_present,
       response_status,
       response_body
FROM scrobble_receipts;

CREATE VIEW outbound_proxy_settings_masked AS
SELECT id,
       enabled,
       scheme,
       host,
       port,
       username,
       COALESCE(octet_length(password_ciphertext) > 0, false) AS password_ciphertext_present,
       version,
       updated_at,
       updated_by
FROM outbound_proxy_settings;

CREATE VIEW steward_messages_masked AS
SELECT id,
       conversation_id,
       sequence,
       role,
       COALESCE(content::jsonb NOT IN ('null','[]','{}','""'), false) AS content_present,
       input_tokens,
       output_tokens,
       created_at,
       COALESCE(context::jsonb NOT IN ('null','[]','{}','""'), false) AS context_present,
       COALESCE(provider_blocks::jsonb NOT IN ('null','[]','{}','""'), false) AS provider_blocks_present,
       cached_input_tokens,
       cache_write_tokens,
       reasoning_tokens
FROM steward_messages;

CREATE VIEW steward_conversations_masked AS
SELECT id,
       user_id,
       COALESCE(title <> '', false) AS title_present,
       mode,
       model,
       status,
       created_at,
       updated_at,
       auto_approved_tools,
       last_read_at,
       last_run_finished_at,
       COALESCE(summary <> '', false) AS summary_present,
       summary_through_message_id,
       summary_updated_at,
       kind
FROM steward_conversations;

CREATE VIEW steward_memories_masked AS
SELECT id,
       user_id,
       COALESCE(content <> '', false) AS content_present,
       created_at,
       updated_at
FROM steward_memories;

CREATE VIEW steward_tool_calls_masked AS
SELECT id,
       message_id,
       position,
       tool_name,
       COALESCE(input::jsonb NOT IN ('null','[]','{}','""'), false) AS input_present,
       COALESCE(output::jsonb NOT IN ('null','[]','{}','""'), false) AS output_present,
       truncated,
       untrusted,
       status,
       error_code,
       duration_ms,
       idempotency_key
FROM steward_tool_calls;

CREATE VIEW steward_plan_items_masked AS
SELECT id,
       plan_id,
       tool_call_id,
       position,
       tool_name,
       COALESCE(input::jsonb NOT IN ('null','[]','{}','""'), false) AS input_present,
       COALESCE(preview::jsonb NOT IN ('null','[]','{}','""'), false) AS preview_present,
       revertible,
       idempotency_key,
       decision,
       COALESCE(result::jsonb NOT IN ('null','[]','{}','""'), false) AS result_present,
       operation_id
FROM steward_plan_items;


CREATE VIEW steward_reviews_masked AS
SELECT id,
       plan_id,
       plan_digest,
       evidence_digest,
       policy_version,
       model,
       status,
       COALESCE(items::jsonb NOT IN ('null','[]','{}','""'), false) AS items_present,
       usage,
       expires_at,
       created_at,
       updated_at
FROM steward_reviews;
