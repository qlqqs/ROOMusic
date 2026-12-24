import { Settings } from "lucide-react";
import type { ReactNode } from "react";
import { EmptyState, LoadFailure, Skeleton } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import type { SettingsDTO } from "../api/decoders";
import { AccessTokens } from "../components/access-tokens";
import { defaultStewardName, isStewardDisabled, useStewardSettings } from "../hooks/use-steward-settings";
import { AgentDefaultMode } from "./agent-default-mode";
import { AgentMemories } from "./agent-memories";
import { AgentModel } from "./agent-model";
import { AgentName } from "./agent-name";
import { MembersSection } from "./members-section";
import styles from "./settings.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

export type AgentSettingsTab = "model" | "chat" | "access";

/** 管理员的自动整理设置（由路由层从整理模块组合进来）：放进“模型用途”卡的几行；inUse 是自动整理已启用。 */
export type CurationRows = { rows: ReactNode; inUse: boolean };

/**
 * 设置 › Agent 的内容，按标签页：模型（连接、模型用途、联网搜索）、对话（名称、默认模式、记忆）、访问（令牌，管理员另有成员）。
 * 成员开关关闭时成员在模型页看到说明；记忆可以查看与删除、不能添加与修改，令牌仍能查看与吊销、不能新建（C3）。
 */
export function AgentSettings({ tab, curation }: { tab: AgentSettingsTab; curation?: CurationRows }) {
  const { viewer } = useViewerScope();
  const disabled = isStewardDisabled(useStewardSettings().error);
  if (tab === "access") {
    return (
      <div className={styles.sections}>
        <AccessTokens admin={viewer.role === "admin"} />
        {viewer.role === "admin" ? <MembersSection /> : null}
      </div>
    );
  }
  return (
    <div className={styles.sections}>
      {tab === "model" ? (
        <WithSettings>{(settings) => <AgentModel settings={settings} curation={curation} />}</WithSettings>
      ) : (
        <>
          {disabled ? null : (
            <WithSettings>
              {(settings) => (
                <>
                  <AgentName settings={settings} />
                  <AgentDefaultMode settings={settings} />
                </>
              )}
            </WithSettings>
          )}
          <AgentMemories readOnly={disabled} />
        </>
      )}
    </div>
  );
}

function WithSettings({ children }: { children: (settings: SettingsDTO) => ReactNode }) {
  const m = useMessages(stewardMessages);
  const settings = useStewardSettings();
  if (isStewardDisabled(settings.error)) {
    return (
      <EmptyState icon={<Settings size={24} />} title={m.disabledTitle}>
        {m.disabledBody(defaultStewardName())}
      </EmptyState>
    );
  }
  if (settings.data !== undefined) return children(settings.data);
  return settings.isError ? <LoadFailure error={settings.error} onRetry={settings.refetch} title={m.loadSettingsFailed} /> : <Skeleton label={m.loadingSettings} lines={4} />;
}
