import { Monitor, Moon, Sun, type LucideIcon } from "lucide-react";
import { useId } from "react";
import { setColorSchemePreference, useColorScheme, type ColorSchemePreference } from "../../shared/lib/color-scheme";
import { useTooltip } from "../../shared/ui";
import styles from "./color-scheme-switch.module.css";
import { messagesFor } from "../../shared/i18n";
import { shellMessages } from "./messages";

/** 三种配色：头像菜单的「外观」一行与「我的」页共用同一组图标与名称。 */
export const colorSchemeOptions: readonly { value: ColorSchemePreference; label: string; icon: LucideIcon }[] = [
  { value: "light", get label() { return messagesFor(shellMessages).light; }, icon: Sun },
  { value: "dark", get label() { return messagesFor(shellMessages).dark; }, icon: Moon },
  { value: "system", get label() { return messagesFor(shellMessages).system; }, icon: Monitor },
];

/**
 * 「我的」页的配色切换：三个图标的单选组（原生单选，方向键切换），选中的一段浮起；名称在读屏名与悬停提示里。
 * labelId 指向行里的「外观」字样，作为单选组的名称。
 */
export function ColorSchemeSwitch({ labelId }: { labelId: string }) {
  const { preference } = useColorScheme();
  const name = useId();
  return (
    <div role="radiogroup" aria-labelledby={labelId} className={styles.switch}>
      {colorSchemeOptions.map((option) => (
        <Option key={option.value} name={name} option={option} checked={option.value === preference} />
      ))}
    </div>
  );
}

function Option({ name, option, checked }: { name: string; option: (typeof colorSchemeOptions)[number]; checked: boolean }) {
  const tip = useTooltip(option.label);
  return (
    <label className={styles.option} data-icon="" {...tip.triggerProps}>
      <input type="radio" name={name} aria-label={option.label} checked={checked} onChange={() => setColorSchemePreference(option.value)} />
      <option.icon size={16} aria-hidden="true" />
      {tip.tooltip}
    </label>
  );
}
