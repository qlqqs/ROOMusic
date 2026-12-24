import { Link } from "@tanstack/react-router";
import { useViewerScope } from "../../features/auth";
import { CurationModelSettings, useCurationSettings } from "../../features/curation";
import { type AgentSettingsTab, AgentSettings, useStewardModels } from "../../features/steward";
import { LinkSegments, Page, type LinkSegment } from "../../shared/ui";
import { messagesFor, useMessages } from "../../shared/i18n";
import styles from "./library-page.module.css";
import { routeMessages } from "./messages";

/** Agent 设置的标签页，模型页是默认的，不写进地址。 */
export type AgentSettingsSearch = { tab?: Exclude<AgentSettingsTab, "model"> | undefined };

const tabs: readonly { key: AgentSettingsTab; readonly label: string }[] = [
  { key: "model", get label() { return messagesFor(routeMessages).tabModel; } },
  { key: "chat", get label() { return messagesFor(routeMessages).tabChat; } },
  { key: "access", get label() { return messagesFor(routeMessages).tabAccess; } },
];

/** 设置 › Agent：模型、对话、访问三个标签页；管理员另有自动整理的模型与限额、成员开关与内网地址放行。所有登录用户都有。 */
export function AgentSettingsPage({ search }: { search: AgentSettingsSearch }) {
  useMessages(routeMessages);
  const { viewer } = useViewerScope();
  const tab = search.tab ?? "model";
  const items: LinkSegment[] = tabs.map((item) => ({ key: item.key, label: item.label, current: tab === item.key, accessibleName: item.label }));
  return (
    <Page title="Agent">
      <LinkSegments
        label="Agent"
        variant="tabs"
        items={items}
        renderLink={(item, props) => <Link to="/settings/agent" search={{ tab: item.key === "model" ? undefined : (item.key as Exclude<AgentSettingsTab, "model">) }} activeOptions={{ explicitUndefined: true }} {...props} />}
      />
      <div className={styles.pane}>{viewer.role === "admin" ? <AdminAgentSettings tab={tab} /> : <AgentSettings tab={tab} />}</div>
    </Page>
  );
}

/**
 * 管理员的设置多出自动整理的几行。整理用的是启用者的模型服务：启用者是别人时，候选列表不适用，只能手填；
 * 当前管理员就是启用者、且审查模型与实际整理模型相同时，提示另选审查模型（U11）。
 */
function AdminAgentSettings({ tab }: { tab: AgentSettingsTab }) {
  const { viewer } = useViewerScope();
  const settings = useCurationSettings().data;
  const models = useStewardModels();
  const enabler = settings?.enabled_by?.id;
  const effectiveModel = settings === undefined ? "" : settings.model || (models?.model ?? "");
  const sameReviewModel = enabler === viewer.id && models !== undefined && effectiveModel !== "" && models.reviewModel === effectiveModel;
  return (
    <AgentSettings
      tab={tab}
      curation={{ rows: <CurationModelSettings sameReviewModel={sameReviewModel} models={enabler === undefined || enabler === viewer.id ? (models?.models ?? []) : []} />, inUse: settings?.enabled === true }}
    />
  );
}
