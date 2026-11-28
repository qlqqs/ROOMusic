# Final design: library-wide redo (全部重新修正 / 全部重新查询 / 全部重新判断 / 全库重扫)

The design covers all six decisions. Three points change or sharpen what you decided:
- **Forced revert** only has real work to do for artist merges and release merges. For names and artist links it is either unnecessary or there is nothing left to undo.
- **Pre-merge favorites:** forcing a release-merge revert must not wipe favorites or ratings users added after the merge (Q3).
- **ADR needed:** forced revert and re-querying confirmed matches contradict the existing "人工改过的不动" rule, so they need a short ADR amendment.

## 0. Baseline, migration number, overlaps
- **Branches:** main is at `b27fc59b`, highest migration `0125`. `task/integration-1128` (`71096dc1`) carries 0126–0129, ending at `0129_artist_manual_aliases`. Our migration is **0130** (`0130_curation_redo.sql`/`.down.sql`); renumber if main moves again.
- **Base our branch on main after integration-1128 merges** (or rebase onto it). It edits files we also touch.
  - Backend: `curation/correction_write.go` (+83), `correction_api.go`, `verification.go` (manual-alias filters at :668, :684), `model_judge.go` (dismissal guard at :151), `work_states.go` (`LoadWorkStates` gains `DismissedFileDigest`), `external_link_revert.go`, `httpapi/handlers.go`, `program/pass.go`, `program/release_state.go`, `program/match_external.go`, `program/model_matcher.go`, `program/queue_projection.go`, `program/queue_query.go`, `catalog/governance/artist_revert.go` (+62), `app/app.go`, `operations/operations.go`.
  - Frontend: `curation/api/endpoints.ts`, `curation/api/decoders.ts`, `hooks/use-match-decisions.ts`, `query-keys.ts`. `curation-process-rows.tsx`, `scan-section.tsx` and `library-page.tsx` do not overlap.
- **New dependency:** integration adds `curation_active_match_dismissals`. Human match dismissals must be excluded from 全部重新查询.

## 1. 全部重新修正 (marker approach confirmed, no problem found)
- Migration: `curation_correction_scopes.redo_requested_at timestamptz`. Writing it does not fire the attention trigger, which only watches `status,result,release_ids` (`0124:220`).
- `RetryCorrections(..., scope="all")` (`correction_api.go:65`), receipt scope `correction/all`:
  `SET redo_requested_at=$stamp, attempts=0 WHERE status='done' AND run_id IS NULL`. Shelved scopes go back to `waiting` as today. Then clear `correction_pause` and reset `correction_since` (`:103`).
- **Claim** (`correction_scopes.go:244,287`): also take `status='done' AND redo_requested_at IS NOT NULL`, set only `run_id`/`claimed_at`, and leave status at `done`. Redo rows sort after `waiting` rows, so they run behind new work.
- **Success** (`correction_write.go:187`): also clear `redo_requested_at`.
- **Failure and release** (`correction_scopes.go:299-310`) and **restart** (`model/scheduler.go:110`): for redo rows, clear `run_id` and keep `done`. After 3 attempts, clear the marker and store `last_error`.
- **Deadlines and progress:** include the marker in the scheduler deadline query (`scheduler.go:171`). `CorrectionProgress` gets `redo_waiting`.

## 2. 全部重新判断
### 2.1 Store "keep" separately (forward only)
- New resolution `kept`. It needs no migration (resolution CHECK is `^[a-z_]{1,32}$`).
  - Add `FinishKept(...)`, a sibling of `FinishUndetermined` (`model_failures.go:101`).
  - Call it from `stewardtools/verification.go:108` when `Verdict=="keep"` and not `blocked`.
  - Call it from the release-merge `keep` mapping (`app/curation_model.go:286`), which passes `{"verdict":"keep"}` to `shelve` (`stewardtools/tools.go:225`).
- `local_items.go:377` and `work_states.go:150` must treat `kept` as final, exactly like `undetermined`.
- Historical `undetermined` rows are re-judged once in Mode A.

### 2.2 Mode A (`mode:"unsettled"`)
- **Kinds:** `verify_name`, `verify_artist_credit`, `verify_artist_merge`, `release_merge`, `local_cleanup`.
- **Rows:** `shelved`, or `resolved/undetermined`.
- **SQL guards:**
  - `PendingTargetVisibleSQL` (`pending_items.go:68`) applies.
  - `local_cleanup` only at the current `LocalRuleVersion` (otherwise `local_submit.go:292` rejects it).
  - Latest row per question key only:
    - `verify_name`: `(target_id, field, track_id)` plus `identity_digest` equal to the work state's;
    - artist kinds: the pair;
    - `release_merge`: `candidates->0->>'release_id'`;
    - `local_cleanup`: overlapping `release_ids`.
  - No open sibling row under the unique open index.
- **SET:** same as `recheck.go:153-156`, plus `resolution=NULL, resolved_at=NULL`, plus `evidence.redo={run, prior_resolution}`. Cancel uses this to restore the row.
- **Receipt:** `judge/unsettled`.

### 2.3 Mode B (`mode:"all"`): model-decided items only
| Old result | Path |
|---|---|
| `undetermined`, `kept`, shelved | Normal reopen, as in Mode A. Nothing was applied, so a new positive verdict applies through the normal checks, and the same verdict leaves things as they were. |
| `different` (negative pair) | Reopen in place with `evidence.rejudge=true`. Exempt it from the pair filters (`pending_items.go:71`, `verification.go:466-473`). New `same`: `finish()` deletes the pair in the same transaction, then applies. `different` again: `ON CONFLICT DO NOTHING`. `undetermined`: keep. One row per pair. |
| `model_verified` (`verification.go:497`) | Shadow re-judge (below). |
| `release_merge` merged by the model | Shadow re-judge. "Model" means a `release_auto_merge` operation (`operations.go:47`) whose `origin.provider_kind='model'` and `conversation_id` equals the item's. Human merges (`release_merge`) are excluded. |

- **Never selected (human-decided):** `suggestion_recorded`, `user_selected`, human-confirmed exceptions, and `artist_web_generation` rows.
- **Shadow mechanism:**
  - A new pending kind `rejudge`. Evidence: `{of, of_kind, prior_verdict, operation_id, snapshot, requested_by, redo_run}`.
  - It maps to a new TaskKind `rejudge`, placed last in `QueueOrder` (`model/queue.go:29`; `modelKindSQL` at `model_queue.go:16`).
  - Visible while the original operation is not reverted.
  - Uses the same zero-tool batch protocol. Add a `rejudge` case to `backgroundPrompt` and to the reply mapping (`app/curation_model.go:205,271`). Verdicts: names typo/keep/undetermined, identity same/different/undetermined, merge merge/keep/undetermined.
  - The handler is the internal tool `submit_rejudge` (new `stewardtools/rejudge.go`, registered at `tools.go:38`). Same verdict, or undetermined → `rejudge_unchanged`.
- **Changed verdict:**
  - Call `Reverter.RevertForced(ctx, requested_by, DerivedKey(item.ID,"revert"), opID)`, a new method next to `revertOperation` (`revert.go:99`).
  - Then apply the new result: identity `different` writes the negative pair. Names `keep` and merge `keep` need nothing more, because the revert writes its suppression.
  - Outcomes: `rejudge_replaced`, `rejudge_replaced_forced`, `rejudge_superseded` (the old result was already gone), or `rejudge_failed` with a code.
  - The derived key makes a crashed revert replayable. A startup sweep in `queue_recovery` re-runs rows that recorded a verdict but have no outcome.
- **Linking item to operation:** add `curation_pending_items.decision_operation_id`.
  - Set it from now on in `verificationWrite.finish` (`verification.go:486`) and in the merge finish (`release_merge.go:60` path).
  - Backfill only where exactly one non-reverted model operation matches `(conversation, target, type)`. Others are reported as `untraceable` and skipped.
- **Question snapshot:**
  - From now on, `ClaimPreparedKind` (`pending_items.go:120`) stores the exact row sent to the model as `evidence.decision_snapshot`, for `verify_*` and `release_merge`.
  - Historical `verify_*`: original evidence plus the operation's before/after.
  - Historical merges: new `ReadMergedReleaseEvidence(opID)`. It loads the target's evidence and splits its media by `media.origin_release_id = source` into a synthetic source, next to `ReadReleaseMergeEvidence` (`release_merge_evidence.go:202`).
  - If a nested merge overwrote `origin_*` (`release_merge_write.go:113`), the question cannot be rebuilt → `rejudge_failed:merge_chain`.

### 2.4 Forced revert
- **Mechanism:** a context flag `operations.WithForcedRevert(ctx)` / `ForcedRevert(ctx)`. It is set only by `RevertForced` and never reachable over HTTP. `RevertExecutor` (`operations/kind.go:66`) is unchanged, and the kinds opt in.

| Kind (operation) | Guard today | With force |
|---|---|---|
| Auto field correction (`verify_name`): `governance/auto_revert.go:105-109`, `track_auto_revert.go:52-55` | Value removed, or rewritten by another operation | No force needed. Human edits live in the manual layer and never block. "Rewritten" means our value is no longer in effect → `superseded`; the handler still writes the suppression (`SuppressReleaseValue`) so the program does not propose it again. |
| External/artist link (`verify_artist_credit`): `external_link_revert.go:80-98`, `artist_link_revert.go:59,171` | Link removed or rewritten | Rewritten or removed → `superseded`. Recommended: do not delete a later human link (Q2). The media-ownership check at :59 can be skipped under force, leaving the media alone. |
| Artist merge (`verify_artist_merge`): `governance/artist_revert.go:286-301` (`artistRevertible` revision check) | Any later edit on the surviving artist | **Forceable.** Skip the revision check, restore the absorbed artists' redirect and overrides from `before`, and keep later rename and links on the survivor. **Fails** if an absorbed artist is missing, its redirect was changed by a later operation, or a later split involves it. |
| Release auto merge (`governance/release_merge_revert.go:31-41`) | Source revision changed, source has own media, later group change/claim/merge | **Forceable** only past the later-`release_group_change` guard. **Fails:** a later claim or merge on either release (media origin overwritten), the source has media of its own, or the source revision changed. |

- **Favorites under a forced merge revert:** `RestoreMergedAlbumState` (`personal/albumfavorites/merge.go:75`) must restore the pre-merge snapshot additively and keep favorites/ratings added after the merge (Q3).

## 3. 全部重新查询
- **Marker:** new column `curation_work_states.redo_requested_at`.
  - The request sets `manual_requested_at = redo_requested_at = $stamp` and `needs_work=true`.
  - Queue rank: `QueueRankSQL` (`model_queue.go:11`) and `program/queue_query.go:21` give `manual_requested_at IS NOT NULL AND manual_requested_at=redo_requested_at` rank **5**, below new work (ranks 1–4).
  - Nothing else changes, because every site that clears `manual_requested_at` already ends the request (`queue_query.go:79`, `edition_review.go:124,262`, `model_recheck.go:118`).
- **Scope "unsettled":** the existing `recheckEligibleSQL` (`unlisted.go:13`) with the low-priority marker.
- **Scope "all":**
  - Included: every visible eligible release.
  - Excluded:
    - human matches (the active link's operation has `origin.confirmed_by` set, or `origin.source<>'curation'`);
    - model-hint matches (`review.Method=="model"`, `release_route.go:63`; read-only per ADR 0010 §4);
    - active dismissals.
  - Matched rows also get `result.full_requery=$stamp`.
- **Routing:** in `release_route.go`, when `full_requery` is set, skip the `fixed`/existing-link path (:58, :127) and the edition-review path (:70) and run `matchWithOptions` from scratch. Then compare before `applyMatch`:
  - Same edition or same group → refresh `checked_at` only.
  - Same group, different edition, certain match → replace through the existing edition-replacement path (`tryReplaceEdition`, `edition_review.go:113`).
  - Different group, certain match → **keep the old link and record conflict `requery_disagrees`** with both candidates in the conflicts list (Q1).
  - New unmatched, conflict or error → keep the old match.
- **Receipt:** `releases/all`.

## 4. 全库重扫 stage machine
- **Table:**
  ```
  curation_redo_runs(
    id uuid PK,
    mode text CHECK IN ('keep_settled','redo_settled'),
    stage text CHECK IN ('scan','corrections','query','judgement','done'),
    state text CHECK IN ('running','succeeded','failed','canceled'),
    scan_id uuid, stage_stamp timestamptz,
    skipped text[] NOT NULL DEFAULT '{}', reason text,
    requested_by uuid NOT NULL REFERENCES users,
    request_key uuid NOT NULL,
    created_at timestamptz, finished_at timestamptz)
  ```
  Plus `UNIQUE(requested_by, request_key)` and a unique partial index `WHERE state='running'`.
- **Runner:** `curation.RedoRunner`, started in `app/app.go` next to the scheduler. It polls every 5 s plus `Wake()`, locks the row `FOR UPDATE`, and advances.
- **Start:** the POST calls `library.StartScan(Mode full)` (`library/scans.go:355`).
  - `Started=false` → `409 scan_running`.
  - A run already active → `409 redo_running` with the run.
- **Stages:**
  1. **scan** → wait until `scan_runs.status` ≠ `running`.
     - `succeeded`, and the program worker has finished a pass since then (`program/worker.go:95`) → next stage.
     - `failed`, `canceled` or `incomplete` → run `failed`, with the reason.
  2. **corrections** → §1 with stamp. Done when no scope is waiting, in progress, or still carries the stamp.
  3. **query** → §3, unsettled for `keep_settled`, all for `redo_settled`. Done when no work state still carries the stamp.
  4. **judgement** → §2, Mode A for `keep_settled`, Mode B for `redo_settled`. Done when no reopened or rejudge item tagged with the run is open.
- **Model or source unavailable:** model not configured or paused → stages 2 and 4 are skipped and listed in `skipped`. MusicBrainz disabled → stage 3 is skipped. A stage stopped by the daily cap or a pause waits, and progress shows the reason.
- **Cancel** (`POST …/redo-runs/{id}/cancel`):
  - During the scan stage: also cancels the scan.
  - Then clears this run's stamps (scopes; work states where `manual_requested_at=redo_requested_at=stamp`).
  - Reopened items still waiting → restored to `prior_resolution`. Waiting rejudge items → `resolved/canceled`.
  - Work already in flight finishes.
- **Lockout:** while a run is active, the standalone redo buttons return `409 redo_running` (Q4).

## 5. API (all admin, same-origin, `Idempotency-Key` UUID; replay through `retryWithReceipt`, `recheck.go:162`)
- `GET /api/v1/admin/curation/redo/preview` returns
  `{corrections:{scopes}, query:{unsettled, all, excluded_human}, judgement:{unsettled, all, by_kind:{…}, untraceable}, model:{available, reason}, run}`
- `POST /corrections/redo` (no body) → `{count}`
- `POST /requery` `{"scope":"all"}` → `{count}`. The existing `POST /recheck` is unchanged.
- `POST /judgements/redo` `{"mode":"unsettled"|"all"}` → `{count, reopened, rejudged}`
- `POST /redo-runs` `{"mode":"keep_settled"|"redo_settled"}` → `202 {run}`
- `POST /redo-runs/{id}/cancel` → `{run}`
- **`GET /progress` additions:**
  - `redo_run: null | {id, mode, state, stage, stage_index, stages:[{name, state: pending|running|done|skipped, remaining}], reason, started_at}`, so the UI can show "正在重扫：第 2 步 模型修正（剩 N 个目录）";
  - `correction.redo_waiting`;
  - `model.rejudge:{waiting, unchanged, replaced, superseded, failed}`.

## 6. Migration 0130 contents
1. Two `redo_requested_at` columns (scopes and work states), plus partial indexes.
2. `curation_pending_items`:
   - add `rejudge` to `target_ck` (last defined in `0093:3-8`);
   - rebuild the open index with `rejudge` excluded;
   - unique `((evidence->>'of')) WHERE kind='rejudge' AND status<>'resolved'`;
   - `decision_operation_id uuid REFERENCES operations(id)`, with backfill.
3. `curation_redo_runs`.
4. Down reverses all of it and turns `kept` back into `undetermined`.
- Round-trip test in the style of `TestPostgreSQLAttentionModelMismatchMigrationRoundTrip`.

## 7. Remaining product questions
- **Q1. A re-query finds a different release group.** (a) keep the old link and raise a conflict [recommended]; (b) replace automatically; (c) keep it silently.
- **Q2. A later human edit replaced the old link.** (a) treat it as already undone and don't delete the human's link [recommended]; (b) delete the human's link as well. The force decision only covers results that are still in effect.
- **Q3. Favorites added after a merge, when the merge is force-reverted.** (a) keep them [recommended]; (b) restore the pre-merge snapshot only.
- **Q4. Standalone redo buttons while 全库重扫 runs.** (a) disable them [recommended]; (b) allow them.
- **Q5. The existing 重新查询 button.** (a) keep its current top priority when used on its own, and use low priority inside 全库重扫 [recommended]; (b) make it low priority too.

## 8. Risks
- Historical shadow questions carry less evidence than the originals, so some verdicts may flip for that reason alone.
- Forced artist or merge reverts overwrite human structure edits made after them; failures are reported per item.
- A full re-query takes days at 1 request/s to MusicBrainz.
- The whole chain is limited by the daily token cap.
- The full scan re-reads every file.
- The ADR rule "人工改过的不动" needs an amendment.

## 9. Implementation steps (separate agents; integration-1128 merged first)
1. **S1 Migration.** Files: `backend/migrations/0130_*`, migration test.
   Test: `sg docker -c "ROOMUSIC_TEST_RUN='TestPostgreSQLCurationRedoMigration' mise exec -- ./scripts/test-integration.sh"`
2. **S2 Correction redo** (needs S1). Files: `correction_api.go`, `correction_scopes.go`, `correction_write.go`, `model/scheduler.go`, handlers.
   Test: `ROOMUSIC_TEST_RUN='TestPostgreSQLFieldLayersScope|TestPostgreSQLCorrectionRedo'`
3. **S3 Keep verdict and Mode A** (needs S1). Files: `model_failures.go`, `stewardtools/verification.go`, `stewardtools/tools.go`, `app/curation_model.go`, `recheck.go`, `local_items.go`, `work_states.go`.
   Tests: `ROOMUSIC_TEST_RUN='TestPostgreSQLJudgeNameKeep|TestPostgreSQLCurationShelved|TestPostgreSQLCurationRedoUnsettled'`; unit: `mise exec -- go test ./internal/curation/... -run 'ModelRules|Verification'`
4. **S4 Re-query** (needs S1). Files: `unlisted.go`, `model_queue.go`, `program/queue_query.go`, `program/release_route.go`, `program/edition_review.go`.
   Test: `ROOMUSIC_TEST_RUN='TestPostgreSQLCurationQueuePriority|TestPostgreSQLRequeryAll'`
5. **S5 Forced revert** (independent). Files: `operations/kind.go`, `governance/artist_revert.go`, `governance/release_merge_revert.go`, `personal/albumfavorites/merge.go`, `curation/revert.go`.
   Test: `ROOMUSIC_TEST_RUN='TestPostgreSQLReleaseMergeRevert|TestPostgreSQLJudgeSameArtistMergeAndRevert|TestPostgreSQLForcedRevert'`
6. **S6 Mode B** (needs S3 and S5). Files: `pending_items.go`, `verification.go`, `model_judge.go`, `release_merge.go`, `release_merge_evidence.go`, `model_queue.go`, `model/queue.go`, `model/item.go`, new `stewardtools/rejudge.go`, `program/queue_recovery.go`, `app/app.go`.
   Test: `ROOMUSIC_TEST_RUN='TestPostgreSQLJudge|TestPostgreSQLRejudge'`
7. **S7 Stage machine and preview** (needs S2, S3, S4, S6). Files: new `curation/redo_runs.go`, `progress.go`, handlers, `app/app.go`, plus the library `StartScan`/cancel ports.
   Test: `ROOMUSIC_TEST_RUN='TestPostgreSQLRedoRun'`
8. **S8 Frontend** (needs the API contract; can start from S7's DTOs). Files:
   - `features/curation/api/endpoints.ts`, `api/decoders.ts`, hooks;
   - `curation-process-rows.tsx`: reorder to 模型修正, 外部查询, 模型判断; add the 全部重新查询 button with a red warning; one 全部重新判断 dialog with the A/B choice and counts;
   - a new 全库重扫 row component;
   - `scan-section.tsx`: rename the row to 程序扫描 and keep the user-supplied dialog copy verbatim;
   - `app/routes/library-page.tsx:45-47`: row order 程序扫描 → curation rows → 全库重扫 → 每天自动扫描.
   Test: `cd frontend && mise exec -- npx vitest run src/features/curation src/app/curation-settings.test.tsx && npm run typecheck && npm run lint`
9. **S9 Specs.**
   - New `.trellis/spec/backend/curation-redo-contracts.md`, linked from `backend/index.md`. `curation-contracts.md` is already 105 KB against the 24 KB limit, so only add pointers to it at :162 and :425.
   - Update `release-merge-contracts.md` and `governance-contracts.md` (forced revert), `scan-coordination-contracts.md` (redo run start), and `frontend/component-guidelines.md` / `interface-layout-guidelines.md` (row order).
   - ADR amendment, e.g. a new ADR 0011.

### Critical Files for Implementation
- /home/qlqq/workspace/ROOMusic/backend/internal/curation/recheck.go
- /home/qlqq/workspace/ROOMusic/backend/internal/curation/correction_scopes.go
- /home/qlqq/workspace/ROOMusic/backend/internal/curation/program/release_route.go
- /home/qlqq/workspace/ROOMusic/backend/internal/catalog/governance/release_merge_revert.go
- /home/qlqq/workspace/ROOMusic/frontend/src/features/curation/components/curation-process-rows.tsx