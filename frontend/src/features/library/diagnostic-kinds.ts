import { messagesFor } from "../../shared/i18n";
import { libraryMessages } from "./messages";
// 诊断类别的中文名。清单按 2026-11-08 后端写入 scan_diagnostics 的位置逐一核对：
// internal/library/scanner.go（扫描与 CUE、读不了的子文件夹 walk_error、空根保护 root_empty、抓轨日志）、
// internal/library 的封面发现（artwork_unreadable）、internal/catalog/identity_plan.go（曲目身份规划）、
// internal/library/scans.go 的 safeDiagnosticMessage（还保留了 staging_read_failure 的旧类别）。
// 后端把不合法或超长的类别归一为 "unknown"。新增类别不会让界面出错：未知类别原样显示。
/** 诊断类别 → 词条键。 */
const diagnosticKindKeys: ReadonlyMap<string, keyof (typeof libraryMessages)["en"]> = new Map(
  Object.entries({
    root_unavailable: "diagRootUnavailable",
    root_empty: "diagRootEmpty",
    walk_error: "diagWalkError",
    permission_error: "diagPermission",
    broken_or_escaped_link: "diagBrokenLink",
    non_regular_file: "diagNonRegular",
    unsupported_cue: "diagUnsupportedCue",
    cue_reference: "diagCueReference",
    parse_failure: "diagParseFailure",
    unsupported_format: "diagUnsupportedFormat",
    incomplete_file: "diagIncomplete",
    rip_log_unreadable: "diagRipLog",
    identity_ambiguous: "diagIdentityAmbiguous",
    content_replaced: "diagContentReplaced",
    identity_deferred: "diagIdentityDeferred",
    fingerprint_failure: "diagFingerprint",
    staging_write_failure: "diagStagingWrite",
    staging_read_failure: "diagStagingRead",
    catalog_write_failure: "diagCatalogWrite",
    artwork_failure: "diagArtwork",
    artwork_unreadable: "diagArtworkUnreadable",
    database_error: "diagDatabase",
    unknown: "diagUnknown",
  } as const),
);

/** 已知类别显示中文名，未知类别原样显示（类别只含小写字母、数字与下划线，可以安全显示）。 */
export function diagnosticKindLabel(kind: string): string {
  const key = diagnosticKindKeys.get(kind);
  return key === undefined ? kind : (messagesFor(libraryMessages)[key] as string);
}

export function isKnownDiagnosticKind(kind: string): boolean {
  return diagnosticKindKeys.has(kind);
}
