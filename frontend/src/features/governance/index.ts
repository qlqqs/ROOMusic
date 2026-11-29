// governance 的公开入口：管理员对发行的受治理写操作（编辑发行信息、调整归组、核对问题、撤销）与对艺人的合并、拆开、改名（M5 ⑤）的界面与命令 hook，
// 元数据页、待认领页、操作记录页与专辑详情里的“修改记录”，侧栏待办入口旁取自缓存的数字，以及它们的接口合同。其他 feature 与 app 只经这里使用，不引用 governance 内部文件。
export { ClaimsView } from "./components/claims-view";
export { parseClaimsSearch, type ClaimsSearch } from "./claims-search";
export { IssuesView } from "./components/issues-view";
export { parseIssuesSearch, type IssuesSearch } from "./issues-search";
export { OperationsView } from "./components/operations-view";
export { parseOperationsSearch, type OperationsSearch } from "./operations-search";
export { useReleaseAdminActions } from "./components/release-admin-actions";
export { ReleaseHistory } from "./components/release-history";
export { useReleaseCommands, type ReleaseCommands } from "./hooks/use-release-commands";
export { useArtistAdminActions } from "./components/artist-admin-actions";
export { ArtistAddName, ArtistNameMenu } from "./components/artist-name-actions";
export { ArtistCandidatesView, type ArtistCandidateStatus } from "./components/artist-candidates-view";
export type { ArtistCandidateKind } from "./api/decoders";
export { useArtistCommands, type ArtistCommands } from "./hooks/use-artist-commands";
export { useCachedTodoCounts } from "./hooks/use-cached-todo-counts";
export { governanceKeys } from "./query-keys";
export type { CurationFilter } from "./hooks/use-operations";
export { operationOriginLabel, sourceName } from "./change-summary";
export { revertOperation } from "./api/endpoints";
export { correctionFieldLabels, displayValue, trackFieldLabels } from "./labels";
export type { CorrectableField } from "./api/decoders";
export { EditTrackDialog } from "./components/edit-track-dialog";
