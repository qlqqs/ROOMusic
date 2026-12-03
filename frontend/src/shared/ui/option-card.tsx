import type { ReactNode } from "react";
import styles from "./option-card.module.css";

type OptionCardProps = {
  type: "radio" | "checkbox";
  name?: string;
  value?: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
  title: ReactNode;
  description?: ReactNode;
  /** 卡片右上角的附加信息（标签、数目）。 */
  aside?: ReactNode;
  /** 选中后在卡片里展开的内容（输入框、补充选项）。 */
  children?: ReactNode;
};

/**
 * 带说明的单选或勾选卡片：主行是 label，点哪里都切换；外观与焦点环见 option-card.module.css。
 * 选中后才展开的内容（children）放在 label 外、卡片框里，可以放输入框。
 */
export function OptionCard({ type, name, value, checked, onChange, disabled = false, title, description, aside, children }: OptionCardProps) {
  return (
    <div className={styles.card}>
      <label className={styles.main}>
        <input type={type} name={name} value={value} checked={checked} disabled={disabled} onChange={(event) => onChange(event.target.checked)} />
        <span className={styles.text}>
          <span className={styles.title}>{title}</span>
          {description === undefined ? null : <span className={styles.description}>{description}</span>}
        </span>
        {aside === undefined ? null : <span className={styles.aside}>{aside}</span>}
      </label>
      {children === undefined || !checked ? null : <div className={styles.extra}>{children}</div>}
    </div>
  );
}
