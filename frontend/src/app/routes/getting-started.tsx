import { Link } from "@tanstack/react-router";
import { ChevronDown, ChevronUp, CircleCheck, Disc3, FolderOpen, FolderPlus, Headphones, Smartphone, Wand } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import { useCatalogStats } from "../../features/catalog";
import { useCurationSettings } from "../../features/curation";
import { useLibrarySetup } from "../../features/library";
import { useRecentReleases } from "../../features/listening";
import { AgentSettingsLink, useStewardEntry } from "../../features/steward";
import { Button, buttonClassName, Panel, ProcessRow, ProcessTable, VisuallyHidden } from "../../shared/ui";
import { StewardIcon } from "../shell/nav-items";
import { gettingStartedSteps, readCollapsed, writeCollapsed, type GettingStartedStep, type StepKey } from "./getting-started-steps";
import styles from "./getting-started.module.css";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

function nameOf(key: StepKey, m: (typeof routeMessages)["en"]): string {
  switch (key) {
    case "library":
      return m.stepLibrary;
    case "listen":
      return m.stepListen;
    case "steward":
      return m.stepSteward;
    case "curation":
      return m.stepCuration;
  }
}

const icons: Record<StepKey, ReactNode> = {
  library: <FolderOpen size={16} />,
  listen: <Headphones size={16} />,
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
    case "listen":
      return (
        <span className={styles.actions}>
          <Link to="/albums" className={linkClass}>
            <Disc3 size={16} aria-hidden="true" />
            {m.goListen}
          </Link>
          <Link to="/settings/clients" className={linkClass}>
            <Smartphone size={16} aria-hidden="true" />
            {m.phoneClients}
          </Link>
        </span>
      );
    case "steward":
      return <AgentSettingsLink className={linkClass}>{m.goToSettings}</AgentSettingsLink>;
    case "curation":
      return (
        <Link to="/settings/background" className={linkClass}>
          {m.goToSettings}
        </Link>
      );
    case null:
      return null;
  }
}

function StepRow({ step }: { step: GettingStartedStep }) {
  const m = useMessages(routeMessages);
  return (
    <ProcessRow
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
  );
}

/**
 * 概览主栏顶部的“开始使用”清单（管理员）：上面是必做的音乐目录、开始听，下面是“可选”小节（管家模型、自动整理），每步一行（图标、名称、现状、去处），做完的打勾、留在原位。
 * 五项数据都读到才出现（读取失败时不出现）；必做两步都完成时整块不出现，可选项做没做都一样。标题行写必做的剩余步数，可以收起，收起状态记在这个浏览器上。
 */
export function GettingStarted({ userId }: { userId: string }) {
  const m = useMessages(routeMessages);
  const library = useLibrarySetup();
  const stats = useCatalogStats();
  const steward = useStewardEntry();
  const curation = useCurationSettings();
  const plays = useRecentReleases();
  const [collapsed, setCollapsed] = useState(() => readCollapsed(userId));
  const listId = useId();
  if (library === undefined || stats.data === undefined || !steward.available || curation.data === undefined || plays.data === undefined) return null;
  const { required, optional } = gettingStartedSteps({
    library,
    albums: stats.data.albums,
    listened: plays.data.has_history,
    stewardConfigured: steward.configured,
    curation: { enabled: curation.data.enabled, everEnabled: curation.data.enabled_at !== null },
  });
  const left = required.filter((step) => !step.done).length;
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
      <div id={listId} className={styles.body} hidden={collapsed}>
        <div className={styles.card}>
          <ProcessTable label={m.gettingStartedSteps}>
            {required.map((step) => (
              <StepRow key={step.key} step={step} />
            ))}
          </ProcessTable>
        </div>
        <h3 className={styles.optional}>
          {m.optional}
          <span className={styles.optionalHint}>{m.optionalHint}</span>
        </h3>
        <div className={styles.card}>
          <ProcessTable label={m.optionalSteps}>
            {optional.map((step) => (
              <StepRow key={step.key} step={step} />
            ))}
          </ProcessTable>
        </div>
      </div>
    </Panel>
  );
}
