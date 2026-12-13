import { useViewerScope } from "../../features/auth";
import { CurationModelSettings, useCurationSettings } from "../../features/curation";
import { AgentSettings, useStewardModels } from "../../features/steward";
import { Page } from "../../shared/ui";

/** 设置 › Agent：管家的名字、模型、访问令牌；管理员另有整理模型、成员开关与内网地址放行。所有登录用户都有。 */
export function AgentSettingsPage() {
  const { viewer } = useViewerScope();
  return (
    <Page title="Agent">
      <AgentSettings curationModel={viewer.role === "admin" ? <CurationModel /> : null} />
    </Page>
  );
}

/** 整理模型一组：当前管理员就是开启者、且他的审查模型与实际整理模型相同时，说明提示去“模型”一组另选审查模型（U11）。 */
function CurationModel() {
  const { viewer } = useViewerScope();
  const settings = useCurationSettings().data;
  const models = useStewardModels();
  const mine = settings?.enabled_by?.id === viewer.id;
  const effectiveModel = settings === undefined ? "" : settings.model || (models?.model ?? "");
  const sameReviewModel = mine && models !== undefined && effectiveModel !== "" && models.reviewModel === effectiveModel;
  return <CurationModelSettings sameReviewModel={sameReviewModel} />;
}
