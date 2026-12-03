import type { StewardReadiness } from "../hooks/use-steward-settings";
import { cx } from "../../../shared/lib/class-names";
import { buttonClassName } from "../../../shared/ui";
import { AgentSettingsLink } from "./settings-link";
import styles from "./thread.module.css";

const texts: Record<Exclude<StewardReadiness, "ready">, { title: string; body: string }> = {
  not_configured: { title: "先接上一个模型", body: "使用你自己的模型接口回答问题、查询曲库。地址和密钥仅供你本人使用。" },
  needs_key: { title: "密钥需要重新填写", body: "无法在此服务器上解密已保存的密钥（服务器的密钥文件已更换）。重新填写后即可继续使用，其他设置不受影响。" },
  no_tool_support: { title: "此模型无法调用工具", body: "需要调用工具才能查询曲库。请更换支持工具调用的模型；如果确定当前模型支持，请在设置中修改检测结果。" },
};

/** 未配置模型时代替输入框的引导：说明、两步做法与“去设置”。compact 用在已有对话的下方。 */
export function SetupGuide({ readiness, name, compact = false }: { readiness: Exclude<StewardReadiness, "ready">; name: string; compact?: boolean }) {
  const text = texts[readiness];
  return (
    <div className={styles.guide} data-compact={compact ? "" : undefined}>
      <h3 className={styles.guideTitle}>{text.title}</h3>
      <p className={styles.guideText}>{readiness === "not_configured" ? `${name}${text.body}` : text.body}</p>
      {readiness === "not_configured" ? (
        <ol className={styles.guideSteps}>
          <li>填接口地址和密钥</li>
          <li>检测通过后选择对话模型</li>
        </ol>
      ) : null}
      <AgentSettingsLink className={cx(buttonClassName("outline"), styles.guideLink)}>前往设置</AgentSettingsLink>
    </div>
  );
}
