import { Play } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Button } from "./button";
import styles from "./process-table.module.css";
import { useMessages } from "../i18n";
import { uiMessages } from "./messages";

/**
 * 处理表：放在设置卡片里，每行一件可以手动触发的事，四列对齐——图标、名称、现状、操作。
 * 各行可以来自不同的 feature（由路由拼装），列宽由整张表共同决定（行用 subgrid），名称列按最长的名称、操作列靠右。
 * 操作占两列：一行有两种做法时用 ProcessAction（左边下拉选做法、右边“开始”），各行的下拉与按钮分别落在同一列、同列等宽；
 * 只有一个控件（停止、重试、开关、链接）时放在最右一列。
 * 卡片窄于 640px 时现状换到名称下方，下拉与按钮再下一行平分整宽；只有一个控件时留在名称那一行的行尾。
 */
export function ProcessTable({ label, children }: { label: string; children: ReactNode }) {
  return (
    <ul role="list" aria-label={label} className={styles.table} data-settings-flush="">
      {children}
    </ul>
  );
}

type ProcessRowProps = {
  /** 行首的小图标（装饰）。 */
  icon: ReactNode;
  name: string;
  /** 现状：一句短话或一个控件（例如时间选择）；没有时留空。 */
  status?: ReactNode;
  /** 行尾的操作；没事可做时不给，行里只写现状。 */
  action?: ReactNode;
  /** 这一行操作的结果提示（成功、失败），占名称到操作的整宽，排在行下方。 */
  feedback?: ReactNode;
  /** 行内的对话框（关着时不占位），放进 li 里，列表里只有 li。 */
  children?: ReactNode;
};

export function ProcessRow({ icon, name, status, action, feedback, children }: ProcessRowProps) {
  return (
    <li className={styles.row}>
      <span className={styles.icon} aria-hidden="true">
        {icon}
      </span>
      <span className={styles.name}>{name}</span>
      {present(status) ? <span className={styles.status}>{status}</span> : null}
      {present(action) ? <span className={styles.action}>{action}</span> : null}
      {present(feedback) ? <div className={styles.feedback}>{feedback}</div> : null}
      {children}
    </li>
  );
}

/** 没给（undefined、null、false）的格子不渲染；各格在 CSS 里有固定的列，缺了一格其余的也不挪位。 */
function present(node: ReactNode): boolean {
  return node !== undefined && node !== null && node !== false;
}

/** ProcessAction 的一种做法：下拉里的名字、选中后“开始”按钮的悬停说明；没事可做或不能做时 disabled，说明写原因。 */
export type ProcessOption = { value: string; label: string; tooltip: string; disabled?: boolean };

type ProcessActionProps = {
  /** 下拉的读屏名，例如“程序扫描的做法”。 */
  label: string;
  /** 第一项是默认选中的（只处理改动或没定的那种），全部重做排在后面。 */
  options: readonly ProcessOption[];
  /** 提交中：按钮写 busyText（“正在…”），点击被忽略。 */
  busy?: boolean;
  busyText?: string;
  /** 整行不能操作（例如还没有目录）；单项不能做用选项的 disabled。 */
  disabled?: boolean;
  onStart: (value: string) => void;
};

/**
 * 处理表一行的操作：左边下拉选做法（默认第一项），右边“开始”。按钮的读屏名是“开始”加选中的做法，悬停说明随选项变；
 * 选中的做法没事可做或不能做时按钮停用，悬停仍能看到原因。选项本身不停用，选到它才看得到为什么不能做。
 */
export function ProcessAction({ label, options, busy = false, busyText, disabled = false, onStart }: ProcessActionProps) {
  const m = useMessages(uiMessages);
  const [value, setValue] = useState(options[0]?.value ?? "");
  const current = options.find((option) => option.value === value) ?? options[0];
  if (current === undefined) return null;
  return (
    <>
      <select aria-label={label} value={current.value} disabled={disabled} onChange={(event) => setValue(event.target.value)}>
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
      <Button
        variant="outline"
        icon={<Play size={16} />}
        aria-label={busy && busyText !== undefined ? busyText : m.startProcess(current.label)}
        tooltip={current.tooltip}
        disabled={disabled || current.disabled === true}
        busy={busy}
        onClick={() => onStart(current.value)}
      >
        {busy && busyText !== undefined ? busyText : m.start}
      </Button>
    </>
  );
}
