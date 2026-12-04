import { Link } from "@tanstack/react-router";
import { ChevronDown, ChevronUp, CircleCheck, FolderOpen, FolderPlus, Wand } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import { useCatalogStats } from "../../features/catalog";
import { useCurationSettings } from "../../features/curation";
import { useLibrarySetup } from "../../features/library";
import { AgentSettingsLink, useStewardEntry } from "../../features/steward";
import { Button, buttonClassName, Panel, ProcessRow, ProcessTable, VisuallyHidden } from "../../shared/ui";
import { StewardIcon } from "../shell/nav-items";
import { gettingStartedSteps, readCollapsed, writeCollapsed, type GettingStartedStep, type StepKey } from "./getting-started-steps";
import styles from "./getting-started.module.css";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

function nameOf(key: StepKey, m: (typeof routeMessages)["en"]): string {
  return key === "library" ? m.stepLibrary : key === "steward" ? m.stepSteward : m.stepCuration;
}

const icons: Record<StepKey, ReactNode> = {
  library: <FolderOpen size={16} />,
  steward: <StewardIcon size={16} />,
  curation: <Wand size={16} />,
};

const linkClass = buttonClassName("outline");

function StepAction({ step }: { step: GettingStartedStep }) {
  const m = useMessages(routeMessages);
  switch (step.action) {
    case "add-root":
      return (
        <Link to="/settings/library" className={linkClass}>
          <FolderPlus size={16} aria-hidden="true" />
          {m.addFolder}
        </Link>
      );
    case "view-library":
      return (
        <Link to="/settings/library" className={linkClass}>
          {m.view}
        </Link>
      );
    case "steward":
      return <AgentSettingsLink className={linkClass}>{m.goToSettings}</AgentSettingsLink>;
    case "curation":
      return (
        <Link to="/settings/library" search={{ tab: "curation" }} className={linkClass}>
          {m.goToSettings}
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
  const m = useMessages(routeMessages);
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
      title={m.gettingStarted}
      action={
        <span className={styles.header}>
          <span className={styles.left}>{m.stepsLeft(left)}</span>
          <Button
            variant="icon"
            icon={collapsed ? <ChevronDown size={16} /> : <ChevronUp size={16} />}
            label={collapsed ? m.expandGettingStarted : m.collapseGettingStarted}
            aria-expanded={!collapsed}
            aria-controls={listId}
            onClick={toggle}
          />
        </span>
      }
    >
      <div id={listId} className={styles.card} hidden={collapsed}>
        <ProcessTable label={m.gettingStartedSteps}>
          {steps.map((step) => (
            <ProcessRow
              key={step.key}
              icon={step.done ? <CircleCheck size={16} className={styles.done} /> : icons[step.key]}
              name={nameOf(step.key, m)}
              status={
                <>
                  {step.status}
                  {step.done ? <VisuallyHidden>{m.stepDone}</VisuallyHidden> : null}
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
