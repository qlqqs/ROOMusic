# Design: 全部重新修正 and 全部重新判断 (Modes A and B)

**Summary.** 全部重新修正 is not as small as assumed: resetting scopes to `waiting` breaks two library-wide views that depend on `status='done'`, so it needs a "redo requested" marker. Mode A is one new UPDATE plus filters. Mode B works as "re-judge in shadow, then revert only the changed verdicts", and only for name and artist verifications. Everything else should be excluded. Eight product decisions (P1–P8) are marked below.

## 0. Corrections to the earlier facts
- **Kinds that still reach the model:** only `local_cleanup`, `release_merge` and the three `verify_*` kinds. `release_match`/`recording_match` were switched off by rule 111, and the queue filters them out (`model_queue.go:26`). If they were put back to waiting they would sit there forever but still be counted (`model/status.go:224`). The same applies to `judge_submitted` and `model_matched`, which ADR 0010 §4 makes read-only. `artist_identity` is the separate manual feature (ADR 0009 §7). All of these are out of scope for both modes.
- **Unique open index:** it does not cover the `verify_*` kinds (`migrations/0093_curation_patrol_queue.sql:12-13`). It only constrains `release_merge` and `local_cleanup`.
- **`undetermined` is not always "no conclusion":** it is also what a `verify_name` **keep** verdict stores, and what a blocked positive verdict (`no_strong_evidence`, …) stores (`stewardtools/verification.go:108`). The release-merge `shelve` tool stores it too (`stewardtools/tools.go:245`). The verdict itself is not saved (`model_failures.go:109`).
- **`model_verified` is set only by the model path** (`verification.go:497`). Human acceptance goes through `FinishException` and leaves the resolution at `suggestion_recorded`. `different` comes only from `FinishIdentityNegative` (`model_judge.go:195-198`). `merged` is set for any merge of those releases, human ones included (`governance/release_merge_write.go:128`).
- **No item-to-operation link:** operations record `origin.conversation_id` (`external_artwork.go:57`), but one conversation holds a batch of items. There is no `pending_item_id`.

## 1. 全部重新修正
Setting `status='waiting'` does keep old values in force (`correctionActive` keys on `scope.operation_id`, `correction_api.go:15`). But two things depend on `status='done'`:
- the `completed_scope` display-name fallback (`migrations/0123_catalog_field_layers.sql:76`);
- 需要关注 readiness, plus a per-row trigger (`0124_catalog_attention_items.sql:25-26,220`).

A library-wide reset would empty the 需要关注 list and change display fallbacks for days (ADR 0010 §7 puts it at roughly 2–3 days per 5000 albums), and it would fire one attention refresh per scope inside one transaction.

**Proposal (P5):** add `redo_requested_at timestamptz` to `curation_correction_scopes`, and keep `status='done'`.
- **Request:** `RetryCorrections(..., "all")` → `UPDATE … SET redo_requested_at=now(), attempts=0 WHERE status='done' AND run_id IS NULL`. Also put `shelved` scopes back as today. Leave `in_progress` and `waiting` alone: resetting an in-flight scope orphans its write (`correction_write.go:187` matches on `run_id`).
- **Idempotency receipt scope:** `"correction/all"`. It must differ from `"correction/"`, which already means shelved only (`correction_api.go:69`).
- **Pause gate:** clear `correction_pause` and reset `correction_since` as the existing retry does (`correction_api.go:103`).
- **Claim:** `ReadyCorrections`/claim (`correction_scopes.go:244-287`) also take `status='done' AND redo_requested_at IS NOT NULL`, set only `run_id`/`claimed_at`, and leave the status alone.
  - On success, the existing done-write clears the marker.
  - On failure, `FailCorrection`/`ReleaseCorrections` (`:299-310`) and the restart reset (`model/scheduler.go:110`) must not move a redo row to `waiting`/`shelved`. After three failures they clear the marker and keep `done` with `last_error` set.
- **Priority:** Correction is already last in the queue order (`model/queue.go:29`). Shared daily cap. Add the marker to the deadline query (`scheduler.go:171`). Add `redo_waiting` to `CorrectionProgress` (`correction_api.go:23`).

## 2. Mode A, 只重判没定论的
Add a new method next to `RetryCuration` (`recheck.go:135`; its scope check at `:136` currently rejects unknown scopes). Receipt scope `"judge/unsettled"`. The SET clause is the same as `recheck.go:153-156`, plus `resolution=NULL, resolved_at=NULL` (the same pattern as `local_items.go:354`).

```sql
WHERE p.artist_web_generation IS NULL
  AND p.kind IN ('local_cleanup','release_merge','verify_name','verify_artist_credit','verify_artist_merge')
  AND (p.status='shelved' OR (p.status='resolved' AND p.resolution='undetermined'))
  AND <PendingTargetVisibleSQL>                       -- pending_items.go:68
  AND (p.kind<>'local_cleanup' OR p.rule_version=$LocalRuleVersion)  -- local_submit.go:292 rejects others
  AND NOT EXISTS (newer row, same question key)        -- see below
  AND NOT EXISTS (open row, same target_type/target_id/kind) for release_merge/local_cleanup  -- unique index
```

Question keys:
- `verify_name`: `(target_id, evidence->>'field', evidence->>'track_id')`, and also `p.identity_digest = work_state.identity_digest`.
- `verify_artist_*`: `(pair_low, pair_high)`.
- `release_merge`: `(target, candidates->0->>'release_id')`.
- `local_cleanup`: overlapping `evidence->'release_ids'`.

**Are undetermined items with changed inputs already superseded?** No. They are left as resolved history and shadowed by a newer row. `QueueVerification` derives the id from the digest (`verification.go:67`), the local item id includes the scope fingerprint (`local_items.go:404`), and the suppression in `UpsertPendingItem` only applies to identical inputs (`work_states.go:150`). So Mode A has to pick the latest row per question, or it duplicates questions and spends tokens on stale ones. Anything still stale is caught at prepare/submit time (`item_stale` → `HandleStaleVerification`, `verification.go:595`).

## 3. Mode B, 全部重判，结论变了才替换
Mode B is Mode A plus two extra paths.

**(a) Items resolved `different` (only a negative pair, no operation).** Re-judge them in place through the normal flow, with `evidence.rejudge=true`.
- Exempt flagged rows from the negative-pair filters in `PendingTargetVisibleSQL` (`pending_items.go:71`) and in `verificationWrite.check` (`verification.go:466-473`).
- `different` again: `FinishIdentityNegative` does `ON CONFLICT DO NOTHING`, so nothing changes.
- `same`: `finish()` deletes the pair in the same transaction, then applies as usual.
- Reopen one row per pair. The sibling sweep at `model_judge.go:198` leaves other rows for the same pair resolved.

**(b) Items resolved `model_verified` (applied; the question no longer exists after applying).** Re-judge them in shadow. Undoing first and redoing on "same" is rejected because a revert adds a suppression ("不再提出", e.g. `correction_revert.go:121`, `artist_link_revert.go:194`), so a same-verdict redo could not write the value again.
- **Mechanism:** add a `rejudge` pending kind. Evidence: `{of, of_kind, question: original.evidence, prior_operation: {id, type, before, after}, requested_by}`.
- **Tool:** `submit_rejudge {item_id, verdict, reason}`. Verdicts: typo/keep/undetermined for names, same/different/undetermined for identities. The tool only records the verdict, with no write tools.
- **Comparison happens in the handler.** Same verdict, or undetermined (P2) → resolve `rejudge_unchanged`.
- **Changed verdict:**
  1. Call a new `Reverter.RevertOperation(actor=requested_by, key=DerivedKey(rejudge.id,"revert"), opID)`, which reuses `revertOperation`/`RevertExecutor` (`revert.go:99`, `operations/kind.go:66`).
  2. If it succeeds, or returns `already_reverted`, write the negative pair for identity kinds and resolve `rejudge_replaced`.
  3. If it conflicts (`revert_conflict`, `revision_conflict`, `not_revertible`, `item_stale`), resolve `rejudge_kept` and keep the code (P4).
- **Crash recovery:** a crashed revert can be replayed with the same derived key. Add a startup sweep for rows left in `rejudge_changed`.
- **Linking item to operation:** add `curation_pending_items.decision_operation_id`. `verificationWrite.finish` (`verification.go:486`) sets it from now on. A migration backfills it where exactly one non-reverted model operation matches `(origin.conversation_id, target, type)`. Ambiguous rows are excluded and reported as `untraceable`.
- **Queue:** in `modelKindSQL` (`model_queue.go:16`), map `rejudge` to a new TaskKind placed last in `QueueOrder` (`model/queue.go:29`). Give it its own visibility rule: target eligible, `decision_operation_id` not reverted.
- **Prompt:** add a `rejudge` case to `firstMessage`/`writeRequirements` (`model/item.go:100-150`). Risk: the original program proof (`VerificationPlan`) cannot be recomputed after applying. Persist the plan in `evidence.decision_proof` from now on. Historical rows get the question plus the operation's before/after only, so less evidence can flip verdicts.

**Excluded from shadow (P1), reasons:**
- `release_merge`/`merged`: the source release is no longer eligible and the prompt cannot be rebuilt. `merged` also covers human merges. Reverting moves media, favorites and positions, and conflicts with later edits.
- `local_cleanup` applied: the "verdict" is a grouping structure, so "same" has no meaning. Regrouping changes release ids and triggers rescans.
- Matches, corrections and artist_identity: see §0.

The undetermined/shelved rows of the two excluded kinds still go through the Mode A path.

**Order of operations:** a credit link can be followed by merges it caused (`queueCreditMerges`, `verification.go:678`). Process `verify_artist_merge` shadows before `verify_artist_credit`; a link revert that conflicts lands in `rejudge_kept`.

**Cost and scheduling:**
- Queue size is the counts in §4; batches of 5 (spec `curation-contracts.md:361`).
- Same `BeforeModelKind` gates (disabled, paused, daily cap; `model_queue.go:71`) and the same shared daily cap.
- Lowest priority, so normal work and corrections go first (P7).
- Token estimate for the dialog: count × the average `item_tokens` of resolved items of that kind, if that column is filled for these kinds (needs checking).

## 4. API
- `GET /api/v1/admin/curation/redo/preview` returns:
  `{corrections:{redo:n, in_progress:m}, judgements:{unsettled:n, all:n, by_kind:{…}, untraceable:k, human_decided:h}, model:{configured, state}}`
  - Use a separate endpoint; these counts are too heavy for the polled `/progress`.
- `POST /api/v1/admin/curation/corrections/redo`: no body, needs `Idempotency-Key`, returns `{count}`. Use a new path, because `decode` rejects an empty body (`httpapi/handlers.go:215`) and the existing route takes no body.
- `POST /api/v1/admin/curation/judgements/redo` with `{"mode":"unsettled"|"all"}` returns `{count, reopened, shadowed}`. Receipt scopes are `judge/unsettled` and `judge/all`, and a mode mismatch gives `409 idempotency_conflict`. Call `h.model.Wake()` on success.
- `/progress`: add `model.rejudge:{waiting, unchanged, replaced, kept}` and `correction.redo_waiting`.

## 5. Migration (0126) and risks
**Migration:**
- add the `redo_requested_at` column;
- add `decision_operation_id` and its backfill;
- add `rejudge` to `curation_pending_items_target_ck` (last defined in 0093);
- add `rejudge` to the exclusion list of the open index, plus a partial unique index on `(evidence->>'of') WHERE kind='rejudge' AND status<>'resolved'`;
- `down` drops all of these.

**Risks:**
- Shadow prompts for historical rows have less evidence, so verdicts may flip for that reason alone.
- Mode A re-judges past `keep` verdicts (P3).
- Revert conflicts leave a mix of old and new results.
- The library-wide UPDATE plus `RefreshFieldLayers` is heavy. Do not call projection for "all".
- The queue may not empty for days under the daily cap.
- `curation-contracts.md` is 105 KB, well over the 24 KB rule. Write the new contract into a new spec file (e.g. `curation-redo-contracts.md`) and link it from `index.md`.

## 6. Product decisions for the user
- **P1 Mode B scope:** (a) only name/artist verifications [recommended]; (b) also release merges, kept when the revert conflicts; (c) everything.
- **P2 New verdict "undetermined" against an old conclusion:** (a) keep the old result [recommended]; (b) undo it.
- **P3 Past `keep` verdicts:** (a) accept that Mode A re-judges them [recommended]; (b) start saving verdicts now and exclude `keep` in future.
- **P4 Revert blocked by a later human edit:** (a) keep the old result and show "N 项因之后有人工修改未替换" with a link to history [recommended]; (b) create a human exception to decide; (c) force the revert.
- **P5 Correction redo:** (a) keep `done` with the marker [recommended]; (b) flip to `waiting` (需要关注 list empties until redone).
- **P6 Model not configured or paused:** (a) disable the buttons and say why [recommended]; (b) queue anyway.
- **P7 Priority:** lowest [recommended], or the same as normal work.
- **P8 Cost:** show an estimate in the dialog, with the same daily cap [recommended].

## 7. Steps
1. **Correction redo.** Migration; `correction_api.go`, `correction_scopes.go`, `correction_write.go`, `model/scheduler.go:110,171`, `httpapi/handlers.go`.
   Test: `sg docker -c "ROOMUSIC_TEST_RUN='TestPostgreSQLFieldLayersScope|TestPostgreSQLCorrectionRedo' mise exec -- ./scripts/test-integration.sh"`
2. **Mode A and preview.** `recheck.go`, handlers.
   Test: `ROOMUSIC_TEST_RUN='TestPostgreSQLCurationShelved|TestPostgreSQLCurationRedoUnsettled'`
3. **Mode B, "different" in place and the operation link.** `pending_items.go:68`, `verification.go:466,486`, `model_judge.go`, migration backfill.
   Test: `ROOMUSIC_TEST_RUN='TestPostgreSQLJudge(Different|Same)'`
4. **Mode B shadow.**
   - New `stewardtools/rejudge.go`, registered at `stewardtools/tools.go:38`.
   - `model_queue.go`, `model/queue.go`, `model/item.go`, `revert.go`; inject the reverter in `app/app.go:454`.
   - New tests in `app/curation_judge_contract_integration_test.go`: same verdict keeps the operation, changed verdict reverts, conflict keeps the old result.
   - Unit: `cd backend && mise exec -- go test ./internal/curation/... -run 'Rejudge|ModelRules'`
5. **Frontend.**
   - `features/curation/api/endpoints.ts` and `decoders`; hooks in `use-corrections.ts` and `use-match-decisions.ts`.
   - `curation-process-rows.tsx`: the JudgementRow dialog with an A/B choice and preview counts; a 全部重新修正 confirm dialog in CorrectionRow.
   - Test: `cd frontend && mise exec -- npx vitest run src/features/curation/components/curation-process-rows.test.tsx && npm run typecheck`

### Critical Files for Implementation
- /home/qlqq/workspace/ROOMusic/backend/internal/curation/recheck.go
- /home/qlqq/workspace/ROOMusic/backend/internal/curation/correction_api.go (with /home/qlqq/workspace/ROOMusic/backend/internal/curation/correction_scopes.go)
- /home/qlqq/workspace/ROOMusic/backend/internal/curation/verification.go
- /home/qlqq/workspace/ROOMusic/backend/internal/curation/stewardtools/verification.go (and the new rejudge tool)
- /home/qlqq/workspace/ROOMusic/frontend/src/features/curation/components/curation-process-rows.tsx