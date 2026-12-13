import { Settings } from "lucide-react";
import type { ReactNode } from "react";
import { EmptyState, LoadFailure, Skeleton } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { AccessTokens } from "../components/access-tokens";
import { defaultStewardName, isStewardDisabled, useStewardSettings } from "../hooks/use-steward-settings";
import { AgentDefaultMode } from "./agent-default-mode";
import { AgentMemories } from "./agent-memories";
import { AgentModel } from "./agent-model";
import { AgentName } from "./agent-name";
import { AgentSearch } from "./agent-search";
import { MembersSection } from "./members-section";
import styles from "./settings.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 设置 › Agent 的内容：名字、新会话的默认模式、模型（含审查模型，C7）、联网搜索（C8）、记忆（C10）、访问令牌，管理员另有“成员”一段（成员开关与内网地址放行）。所有登录用户都有这一栏。
 * 成员开关关闭时成员看到说明，名字、模型与联网搜索不显示；记忆（C10）与访问令牌两组保留：记忆可以查看与删除、不能添加与修改，
 * 令牌仍能查看与吊销、不能新建（C3）。curationModel 是管理员的“整理模型”一组（由路由层从整理模块组合进来），放在“模型”下面。
 */
export function AgentSettings({ curationModel }: { curationModel?: ReactNode }) {
  const m = useMessages(stewardMessages);
  const { viewer } = useViewerScope();
  const settings = useStewardSettings();
  const disabled = isStewardDisabled(settings.error);
  return (
    <div className={styles.sections}>
      {disabled ? (
        <EmptyState icon={<Settings size={24} />} title={m.disabledTitle}>
          {m.disabledBody(defaultStewardName())}
        </EmptyState>
      ) : settings.data === undefined ? (
        settings.isError ? <LoadFailure error={settings.error} onRetry={settings.refetch} title={m.loadSettingsFailed} /> : <Skeleton label={m.loadingSettings} lines={4} />
      ) : (
        <>
          <AgentName settings={settings.data} />
          <AgentDefaultMode settings={settings.data} />
          <AgentModel settings={settings.data} />
          {curationModel}
          <AgentSearch settings={settings.data} />
        </>
      )}
      <AgentMemories readOnly={disabled} />
      <AccessTokens admin={viewer.role === "admin"} />
      {viewer.role === "admin" ? <MembersSection /> : null}
    </div>
  );
}
