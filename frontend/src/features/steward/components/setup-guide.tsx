import type { StewardReadiness } from "../hooks/use-steward-settings";
import { cx } from "../../../shared/lib/class-names";
import { buttonClassName } from "../../../shared/ui";
import { AgentSettingsLink } from "./settings-link";
import styles from "./thread.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

const texts: Record<Exclude<StewardReadiness, "ready">, { title: string; body: string }> = {
  not_configured: {
    get title() { return messagesFor(stewardMessages).sgNotConfiguredTitle; },
    get body() { return messagesFor(stewardMessages).sgNotConfiguredBody; },
  },
  needs_key: {
    get title() { return messagesFor(stewardMessages).sgNeedsKeyTitle; },
    get body() { return messagesFor(stewardMessages).sgNeedsKeyBody; },
  },
  no_tool_support: {
    get title() { return messagesFor(stewardMessages).sgNoToolsTitle; },
    get body() { return messagesFor(stewardMessages).sgNoToolsBody; },
  },
};

/** 未配置模型时代替输入框的引导：说明、两步做法与“去设置”。compact 用在已有对话的下方。 */
export function SetupGuide({ readiness, name, compact = false }: { readiness: Exclude<StewardReadiness, "ready">; name: string; compact?: boolean }) {
  const m = useMessages(stewardMessages);
  const text = texts[readiness];
  return (
    <div className={styles.guide} data-compact={compact ? "" : undefined}>
      <h3 className={styles.guideTitle}>{text.title}</h3>
      <p className={styles.guideText}>{readiness === "not_configured" ? `${name}${text.body}` : text.body}</p>
      {readiness === "not_configured" ? (
        <ol className={styles.guideSteps}>
          <li>{m.sgStep1}</li>
          <li>{m.sgStep2}</li>
        </ol>
      ) : null}
      <AgentSettingsLink className={cx(buttonClassName("outline"), styles.guideLink)}>{m.goToSettings}</AgentSettingsLink>
    </div>
  );
}
