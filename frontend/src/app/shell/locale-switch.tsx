import { Globe } from "lucide-react";
import { useId, type ReactNode } from "react";
import { messagesFor, setLocalePreference, useLocale, type LocalePreference } from "../../shared/i18n";
import { useTooltip } from "../../shared/ui";
import styles from "./color-scheme-switch.module.css";
import glyph from "./locale-switch.module.css";
import { shellMessages } from "./messages";

/**
 * 三种语言偏好：头像菜单「外观」下的「语言」一行与「我的」页共用。图标是语言自己的字（“中”“En”），跟随浏览器用地球；
 * 语言名用它自己的文字写（简体中文、English），在读屏名与悬停提示里。
 */
export const localeOptions: readonly { value: LocalePreference; label: string; icon: () => ReactNode }[] = [
  {
    value: "zh-CN",
    get label() { return messagesFor(shellMessages).languageZh; },
    icon: () => <span className={glyph.glyph} lang="zh-CN" aria-hidden="true">{messagesFor(shellMessages).glyphZh}</span>,
  },
  {
    value: "en",
    get label() { return messagesFor(shellMessages).languageEn; },
    icon: () => <span className={glyph.glyph} lang="en" aria-hidden="true">{messagesFor(shellMessages).glyphEn}</span>,
  },
  { value: "system", get label() { return messagesFor(shellMessages).languageSystem; }, icon: () => <Globe size={16} aria-hidden="true" /> },
];

/** 「我的」页的语言切换：与配色切换同样的三段单选组；选中后写入偏好并整页重载。labelId 指向行里的「语言」字样。 */
export function LocaleSwitch({ labelId }: { labelId: string }) {
  const { preference } = useLocale();
  const name = useId();
  return (
    <div role="radiogroup" aria-labelledby={labelId} className={styles.switch}>
      {localeOptions.map((option) => (
        <Option key={option.value} name={name} option={option} checked={option.value === preference} />
      ))}
    </div>
  );
}

function Option({ name, option, checked }: { name: string; option: (typeof localeOptions)[number]; checked: boolean }) {
  const tip = useTooltip(option.label);
  return (
    <label className={styles.option} data-icon="" {...tip.triggerProps}>
      <input type="radio" name={name} aria-label={option.label} checked={checked} onChange={() => setLocalePreference(option.value)} />
      {option.icon()}
      {tip.tooltip}
    </label>
  );
}
