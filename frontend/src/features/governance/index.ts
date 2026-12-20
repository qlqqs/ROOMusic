// governance 的公开入口：管理员对发行的受治理写操作（编辑发行信息、调整归组、核对问题、认领、撤销）与对艺人的合并、拆开、改名（M5 ⑤）的界面与命令 hook，
// 操作记录页与专辑详情里的“修改记录”，待处理页组合详情用的部件，以及它们的接口合同。其他 feature 与 app 只经这里使用，不引用 governance 内部文件。
export { OperationsView } from "./components/operations-view";
export { parseOperationsSearch, type OperationsSearch } from "./operations-search";
export { useReleaseAdminActions } from "./components/release-admin-actions";
export { ReleaseCoverVeil } from "./components/cover/cover-veil";
export { ReleaseDescriptionAdmin } from "./components/release-description-admin";
export { ArtworkIssueSection } from "./components/cover/artwork-issue-section";
export { ReleaseHistory } from "./components/release-history";
export { useReleaseCommands, type ReleaseCommands } from "./hooks/use-release-commands";
export { useArtistAdminActions } from "./components/artist-admin-actions";
export { ArtistAddName, ArtistNameMenu } from "./components/artist-name-actions";
export type { ArtistCandidateKind } from "./api/decoders";
export { useArtistCommands, type ArtistCommands } from "./hooks/use-artist-commands";
export { governanceKeys } from "./query-keys";
export type { CurationFilter } from "./hooks/use-operations";
export { operationOriginLabel, sourceName } from "./change-summary";
export { fetchOperations, revertOperation } from "./api/endpoints";
export { UndoOperationButton } from "./components/undo-operation-button";
export { correctionFieldLabels, displayValue, trackFieldLabels } from "./labels";
export type { CorrectableField } from "./api/decoders";
export { EditTrackDialog } from "./components/edit-track-dialog";
// 待处理页（features/inbox）组合详情用的部件：结果提示、问题各节与操作、认领详情。
export { ReleaseCommandNotice } from "./components/release-command-notice";
export { ArtistCommandNotice } from "./components/artist-command-notice";
export { undoIntent as releaseUndoIntent } from "./components/release-admin-actions";
export { useReleaseIssues } from "./hooks/use-issues";
export { CorrectionShelvedSection, FieldsSection, GroupingSection, MissingTracksSection, ReviewState, type ReviewSubject } from "./components/release-issues-detail";
export { RecoveryAction, ReviewAction, useFieldIssueActions } from "./components/issue-actions";
export { ClaimDetail } from "./components/claim-detail";
export { useClaim } from "./hooks/use-claims";
export type { FieldIssueDTO, HandledByDTO, ReleaseIssuesDTO } from "./api/decoders";
export { ArtistCandidatePane, type ArtistCandidateRowDTO } from "./components/artist-candidate-pane";
export type { ClaimEntryDTO } from "./api/decoders";
