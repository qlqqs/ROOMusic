import { Link } from "@tanstack/react-router";
import { ChevronDown, ChevronUp, CircleCheck, FolderOpen, FolderPlus, Wand } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import { useCatalogStats } from "../../features/catalog";
import { useCurationSettings } from "../../features/curation";
import { useLibrarySetup } from "../../features/library";
import { AgentSettingsLink, useStewardEntry } from "../../features/steward";
import { formatCount } from "../../shared/lib/number";
import { Button, buttonClassName, Panel, ProcessRow, ProcessTable, VisuallyHidden } from "../../shared/ui";
import { StewardIcon } from "../shell/nav-items";
import { gettingStartedSteps, readCollapsed, writeCollapsed, type GettingStartedStep, type StepKey } from "./getting-started-steps";
import styles from "./getting-started.module.css";

const names: Record<StepKey, string> = { library: "音乐目录", steward: "管家模型", curation: "自动整理" };

const icons: Record<StepKey, ReactNode> = {
  library: <FolderOpen size={16} />,
  steward: <StewardIcon size={16} />,
  curation: <Wand size={16} />,
};

const linkClass = buttonClassName("outline");

function StepAction({ step }: { step: GettingStartedStep }) {
  switch (step.action) {
    case "add-root":
      return (
        <Link to="/settings/library" className={linkClass}>
          <FolderPlus size={16} aria-hidden="true" />
          添加目录
        </Link>
      );
    case "view-library":
      return (
        <Link to="/settings/library" className={linkClass}>
          查看
        </Link>
      );
    case "steward":
      return <AgentSettingsLink className={linkClass}>去设置</AgentSettingsLink>;
    case "curation":
      return (
        <Link to="/settings/library" search={{ tab: "curation" }} className={linkClass}>
          去设置
        </Link>
      );
    case null:
      return null;
  }
}

/**
 * 概览主栏顶部的“开始使用”清单（管理员）：音乐目录、管家模型、自动整理三步，每步一行（图标、名称、现状、去处），做完的打勾、留在原位。
 * 四项数据都读到才出现（读取失败时不出现）；三步都完成时整块不出现。标题行写剩余步数，可以收起，收起状态记在这个浏览器上。
 */
export function GettingStarted({ userId }: { userId: string }) {
  const library = useLibrarySetup();
  const stats = useCatalogStats();
  const steward = useStewardEntry();
  const curation = useCurationSettings();
  const [collapsed, setCollapsed] = useState(() => readCollapsed(userId));
  const listId = useId();
  if (library === undefined || stats.data === undefined || !steward.available || curation.data === undefined) return null;
  const steps = gettingStartedSteps({
    library,
    albums: stats.data.albums,
    stewardConfigured: steward.configured,
    curation: { enabled: curation.data.enabled, everEnabled: curation.data.enabled_at !== null },
  });
  const left = steps.filter((step) => !step.done).length;
  if (left === 0) return null;
  const toggle = () => {
    writeCollapsed(userId, !collapsed);
    setCollapsed(!collapsed);
  };
  return (
    <Panel
      title="开始使用"
      action={
        <span className={styles.header}>
          <span className={styles.left}>还差 {formatCount(left)} 步</span>
          <Button
            variant="icon"
            icon={collapsed ? <ChevronDown size={16} /> : <ChevronUp size={16} />}
            label={collapsed ? "展开开始使用" : "收起开始使用"}
            aria-expanded={!collapsed}
            aria-controls={listId}
            onClick={toggle}
          />
        </span>
      }
    >
      <div id={listId} className={styles.card} hidden={collapsed}>
        <ProcessTable label="开始使用的步骤">
          {steps.map((step) => (
            <ProcessRow
              key={step.key}
              icon={step.done ? <CircleCheck size={16} className={styles.done} /> : icons[step.key]}
              name={names[step.key]}
              status={
                <>
                  {step.status}
                  {step.done ? <VisuallyHidden>，已完成</VisuallyHidden> : null}
                </>
              }
              action={step.action === null ? undefined : <StepAction step={step} />}
            />
          ))}
        </ProcessTable>
      </div>
    </Panel>
  );
}
