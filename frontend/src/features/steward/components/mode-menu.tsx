import { ChevronDown, CircleAlert, type LucideIcon, ShieldCheck, Zap } from "lucide-react";
import { type MenuAction, useMenu } from "../../../shared/ui";
import type { StewardMode } from "../api/decoders";
import styles from "./thread.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

// 模式：输入框下的按钮显示当前模式，点开是菜单，输入框里按 Shift+Tab 轮换。Assistant 与 Operator 随 C6，Steward 随 C7。

type ModeInfo = { name: string; icon: LucideIcon; description: string };

export const modeInfo: Readonly<Record<StewardMode, ModeInfo>> = {
  assistant: { name: "Assistant", icon: CircleAlert, get description() { return messagesFor(stewardMessages).assistantDesc; } },
  steward: { name: "Steward", icon: ShieldCheck, get description() { return messagesFor(stewardMessages).stewardDesc; } },
  operator: { name: "Operator", icon: Zap, get description() { return messagesFor(stewardMessages).operatorDesc; } },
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
  const m = useMessages(stewardMessages);
  const info = modeInfo[current];
  const actions: MenuAction[] = selectableModes.map((mode) => {
    const { name, icon: Icon, description } = modeInfo[mode];
    return {
      id: `mode:${mode}`,
      label: name,
      description,
      icon: <Icon size={14} />,
      // 勾号只是图形；“当前”写在项名里，读屏也能知道。
      ...(mode === current ? { hint: m.current } : {}),
      onSelect: () => {
        if (mode !== current) onSelect(mode);
      },
    };
  });
  const menu = useMenu({
    label: m.mode,
    actions,
    placement: "above",
    footer: (
      <>
        <kbd>Shift</kbd> + <kbd>Tab</kbd> {m.switchInInput}
      </>
    ),
  });
  const Icon = info.icon;
  return (
    <>
      <button type="button" className={styles.modeButton} {...menu.triggerProps} disabled={disabled} aria-label={m.modeLabel(info.name, info.description)} title={m.modeTitle2(info.name, info.description)}>
        <Icon size={14} aria-hidden="true" />
        <span className={styles.modeName}>{info.name}</span>
        <ChevronDown size={14} aria-hidden="true" className={styles.modeChevron} />
      </button>
      {menu.menu}
    </>
  );
}
