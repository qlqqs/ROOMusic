// steward 的公开入口（轻量部分，随外壳一起加载）：入口与名字、去管家设置的链接、面板状态、登出时的清理、页面上下文与个人数据刷新的接线（由 app 提供），
// 以及设置页的 Agent 栏目（由设置路由按需加载）。
// 对话界面（面板、整页、Markdown）在 ./chat，由外壳与路由按需加载。
import { resetDock } from "./dock-store";
import { resetPlans } from "./run/plan-store";
import { resetReviews } from "./run/review-store";
import { resetRuns } from "./run/run-store";

export { AgentSettings, type AgentSettingsTab } from "./settings/agent-settings";
export { stewardPrivateQueries } from "./query-keys";
export { StewardHandoffButton, useStewardHandoff } from "./components/handoff-button";
export { StewardPlaylistButton } from "./components/generate-playlist-button";
export { handoffPrompts } from "./handoff-prompts";
export { ReportCard, ReportIcon } from "./report/report-card";
export { reportDecoder, type ReportDTO } from "./report/decoders";
export { DOCK_WIDTH_DEFAULT, DOCK_WIDTH_MAX, DOCK_WIDTH_MIN, preferBlankConversation, setDockOpen, setDockWidth, toggleDock, useDockState } from "./dock-store";
export { defaultStewardName, useStewardEntry, useStewardModels } from "./hooks/use-steward-settings";
export { AgentSettingsLink } from "./components/settings-link";
export { useStewardActivity, type StewardActivity } from "./hooks/use-steward-activity";
export { useRefreshAccessTokens } from "./hooks/use-access-tokens";
export { StewardHostProvider, type StewardDataScope, type StewardHost, type StewardReferenceArt, type StewardReferencePlay } from "./context/host";
export type { PageKind, StewardPageContext, StewardPlaybackContext } from "./context/context";
export type { StewardDraftPlaylist } from "./draft/drafts";

/** 登出或换用户：中止进行中的回答，清掉面板里的会话、草稿、结束信息与方案、审查的界面状态。 */
export function resetStewardState(): void {
  resetRuns();
  resetPlans();
  resetReviews();
  resetDock();
}
