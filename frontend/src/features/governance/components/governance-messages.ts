import { messagesFor } from "../../../shared/i18n";
import { governanceMessages } from "../messages";
// 管理员对发行的写操作按错误码覆盖的文案：界面按错误码选文案，不比较后端 message 的字符串；
// 没有列出的错误码（例如 invalid_correction，后端给出的是具体的、可以直接展示的说明）显示后端的安全 message。

export const governanceFailureMessages = {
  get revision_conflict() { return messagesFor(governanceMessages).failRevisionConflict; },
  get idempotency_conflict() { return messagesFor(governanceMessages).failIdempotencyConflict; },
  get not_found() { return messagesFor(governanceMessages).failNotFound; },
  get group_not_found() { return messagesFor(governanceMessages).failGroupNotFound; },
  get not_in_group() { return messagesFor(governanceMessages).failNotInGroup; },
  get same_group() { return messagesFor(governanceMessages).failSameGroup; },
  get already_alone() { return messagesFor(governanceMessages).failAlreadyAlone; },
  get no_changes() { return messagesFor(governanceMessages).failNoChanges; },
  get not_revertible() { return messagesFor(governanceMessages).failNotRevertible; },
  get already_reverted() { return messagesFor(governanceMessages).failAlreadyReverted; },
  get revert_conflict() { return messagesFor(governanceMessages).failRevertConflict; },
  get issue_changed() { return messagesFor(governanceMessages).failIssueChanged; },
  get release_merged() { return messagesFor(governanceMessages).failReleaseMerged; },
  get merge_chain() { return messagesFor(governanceMessages).failMergeChain; },
  get release_too_large() { return messagesFor(governanceMessages).failReleaseTooLarge; },
  get merge_changed() { return messagesFor(governanceMessages).failMergeChanged; },
  get forbidden() { return messagesFor(governanceMessages).failForbidden; },
} as const;

// 艺人的治理（M5 ⑤）：同样按错误码选文案。
export const artistFailureMessages = {
  get revision_conflict() { return messagesFor(governanceMessages).artistFailRevisionConflict; },
  get idempotency_conflict() { return messagesFor(governanceMessages).artistFailIdempotencyConflict; },
  get not_found() { return messagesFor(governanceMessages).artistFailNotFound; },
  get same_artist() { return messagesFor(governanceMessages).artistFailSameArtist; },
  get artist_redirected() { return messagesFor(governanceMessages).artistFailArtistRedirected; },
  get artist_scope_changed() { return messagesFor(governanceMessages).artistFailArtistScopeChanged; },
  get artist_scope_too_large() { return messagesFor(governanceMessages).artistFailArtistScopeTooLarge; },
  get artist_catalog_not_ready() { return messagesFor(governanceMessages).artistFailArtistCatalogNotReady; },
  get invalid_artist_name() { return messagesFor(governanceMessages).artistFailInvalidArtistName; },
  get no_changes() { return messagesFor(governanceMessages).artistFailNoChanges; },
  get alias_exists() { return messagesFor(governanceMessages).artistFailAliasExists; },
  get alias_in_use() { return messagesFor(governanceMessages).artistFailAliasInUse; },
  get alias_not_found() { return messagesFor(governanceMessages).artistFailAliasNotFound; },
  get forbidden() { return messagesFor(governanceMessages).artistFailForbidden; },
} as const;
