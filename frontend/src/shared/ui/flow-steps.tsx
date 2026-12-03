import type { ReactNode } from "react";
import styles from "./flow-steps.module.css";

export type FlowStepLinkProps = { className: string; "aria-label": string; children: ReactNode };

type FlowStepProps = {
  icon: ReactNode;
  name: string;
  /** 这一步现在的状况（一到两行短字）；还没读到时为 null，显示省略号。 */
  value: ReactNode | null;
  /** 读屏名里的状况（value 是图文混排时另给一句）。 */
  valueText: string;
  /** active：正在进行（图标外一圈转动的细环）；attention：等人处理（金色）。 */
  tone?: "default" | "active" | "attention";
  /** 整步是一个链接（切到对应的标签页或页面），由调用方渲染。 */
  renderLink: (props: FlowStepLinkProps) => ReactNode;
};

/** 流程条的一步：圆形图标、名字与现状；整步是链接。 */
export function FlowStep({ icon, name, value, valueText, tone = "default", renderLink }: FlowStepProps) {
  return (
    <li className={styles.step} data-tone={tone}>
      {renderLink({
        className: styles.link ?? "",
        "aria-label": `${name}：${valueText}`,
        children: (
          <>
            <span className={styles.knob} aria-hidden="true">
              {icon}
            </span>
            <span className={styles.name} aria-hidden="true">
              {name}
            </span>
            <span className={styles.value} aria-hidden="true">
              {value ?? "…"}
            </span>
          </>
        ),
      })}
    </li>
  );
}

/**
 * 流程条（设置 › 曲库）：曲库从目录到等人决定的几步排成一行，步与步之间一条细线；每步写现状，点一下去对应的地方。
 * 可用宽度窄于 640px 时换成两列。步骤由各 feature 提供（FlowStep），这里只管排版。
 */
export function FlowSteps({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className={styles.frame}>
      <ol className={styles.flow} aria-label={label}>
        {children}
      </ol>
    </div>
  );
}
