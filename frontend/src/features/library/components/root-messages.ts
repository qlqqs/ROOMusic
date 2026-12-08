import { messagesFor } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

// 目录、扫描写操作按错误码覆盖的文案（中英词条见 ../messages.ts）；用 getter 在取值时按当前语言给出。
export const rootFailureMessages = {
  get invalid_library_path() { return messagesFor(libraryMessages).rootInvalidPath; },
  get revision_conflict() { return messagesFor(libraryMessages).rootRevisionConflict; },
  get idempotency_conflict() { return messagesFor(libraryMessages).rootIdempotencyConflict; },
  get not_found() { return messagesFor(libraryMessages).rootNotFound; },
  // 停用、恢复与新增不会遇到正在扫描；只有移除目录会。
  get scan_running() { return messagesFor(libraryMessages).removeScanRunning; },
} as const;

export const exclusionFailureMessages = {
  get invalid_library_path() { return messagesFor(libraryMessages).cannotOpenFolder; },
  get revision_conflict() { return messagesFor(libraryMessages).rootRevisionConflict; },
  get idempotency_conflict() { return messagesFor(libraryMessages).rootIdempotencyConflict; },
  get not_found() { return messagesFor(libraryMessages).rootNotFound; },
  get exclusion_limit() { return messagesFor(libraryMessages).tooManyExclusions; },
} as const;

export const relocateFailureMessages = {
  get invalid_library_path() { return messagesFor(libraryMessages).cannotOpenFolder; },
  get revision_conflict() { return messagesFor(libraryMessages).relocateRevisionConflict; },
  get idempotency_conflict() { return messagesFor(libraryMessages).rootIdempotencyConflict; },
  get not_found() { return messagesFor(libraryMessages).rootNotFound; },
  get scan_running() { return messagesFor(libraryMessages).scanRunningRetry; },
  get path_already_registered() { return messagesFor(libraryMessages).alreadyAdded; },
} as const;

export const scanFailureMessages = {
  get scan_coordination_unavailable() { return messagesFor(libraryMessages).scanCoordinationUnavailable; },
  get not_found() { return messagesFor(libraryMessages).scanNotFound; },
} as const;

export const rootOperationErrorMessages: Readonly<Record<string, string>> = {
  get operation_failed() { return messagesFor(libraryMessages).opFailed; },
  get scan_running() { return messagesFor(libraryMessages).opScanRunning; },
  get revision_conflict() { return messagesFor(libraryMessages).opRevisionConflict; },
  get invalid_library_path() { return messagesFor(libraryMessages).cannotOpenFolder; },
  get path_already_registered() { return messagesFor(libraryMessages).alreadyAdded; },
  get exclusion_limit() { return messagesFor(libraryMessages).tooManyExclusions; },
};

export function rootOperationErrorFallback(): string {
  return messagesFor(libraryMessages).opFallback;
}
