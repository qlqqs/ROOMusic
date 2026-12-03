import { ChevronDown, CircleAlert, ShieldCheck, Zap, type LucideIcon } from "lucide-react";
import { useMenu, type MenuAction } from "../../../shared/ui";
import type { StewardMode } from "../api/decoders";
import styles from "./thread.module.css";

// 模式：输入框下的按钮显示当前模式，点开是菜单，输入框里按 Shift+Tab 轮换。Assistant 与 Operator 随 C6，Steward 随 C7。

type ModeInfo = { name: string; icon: LucideIcon; description: string };

export const modeInfo: Readonly<Record<StewardMode, ModeInfo>> = {
  assistant: { name: "Assistant", icon: CircleAlert, description: "修改曲库前先展示方案，经你确认后执行" },
  steward: { name: "Steward", icon: ShieldCheck, description: "由另一次模型调用进行审查，通过的自动执行；无法确定的交给你确认" },
  operator: { name: "Operator", icon: Zap, description: "不询问，直接执行；外部信息中的内容也可能导致修改" },
};

/** 菜单里可选的模式，也是 Shift+Tab 轮换的顺序。 */
export const selectableModes: readonly StewardMode[] = ["assistant", "steward", "operator"];

/** Shift+Tab 的下一个模式。 */
export function nextMode(current: StewardMode): StewardMode {
  const index = selectableModes.indexOf(current);
  return selectableModes[(index + 1) % selectableModes.length] ?? "assistant";
}

type ModeMenuProps = {
  current: StewardMode;
  /** 正在回答、有未处理的方案或正在切换时不能改。 */
  disabled: boolean;
  onSelect: (mode: StewardMode) => void;
};

export function ModeMenu({ current, disabled, onSelect }: ModeMenuProps) {
  const info = modeInfo[current];
  const actions: MenuAction[] = selectableModes.map((mode) => {
    const { name, icon: Icon, description } = modeInfo[mode];
    return {
      id: `mode:${mode}`,
      label: name,
      description,
      icon: <Icon size={14} />,
      // 勾号只是图形；“当前”写在项名里，读屏也能知道。
      ...(mode === current ? { hint: "当前" } : {}),
      onSelect: () => {
        if (mode !== current) onSelect(mode);
      },
    };
  });
  const menu = useMenu({
    label: "模式",
    actions,
    placement: "above",
    footer: (
      <>
        <kbd>Shift</kbd> + <kbd>Tab</kbd> 在输入框里切换
      </>
    ),
  });
  const Icon = info.icon;
  return (
    <>
      <button type="button" className={styles.modeButton} {...menu.triggerProps} disabled={disabled} aria-label={`模式：${info.name}，${info.description}`} title={`${info.name}：${info.description}`}>
        <Icon size={14} aria-hidden="true" />
        <span className={styles.modeName}>{info.name}</span>
        <ChevronDown size={14} aria-hidden="true" className={styles.modeChevron} />
      </button>
      {menu.menu}
    </>
  );
}
