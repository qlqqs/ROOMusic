import { Pause, Play } from "lucide-react";
import { cx } from "../lib/class-names";
import { Button } from "./button";
import styles from "./play-button.module.css";

export type PlayButtonSize = "row" | "bar" | "card" | "page" | "stage";

const iconSize: Readonly<Record<PlayButtonSize, number>> = { row: 14, bar: 16, card: 18, page: 22, stage: 26 };

type PlayButtonProps = {
  /** 读屏名与悬停提示，如“播放整张专辑”“暂停播放”。 */
  label: string;
  /** 显示暂停图标（正在播放这一项时）。 */
  playing?: boolean;
  size: PlayButtonSize;
  tone: "ink" | "accent";
  /** 悬停提示另给文字（停用的原因）；不给时提示就是 label。 */
  tooltip?: string | undefined;
  busy?: boolean;
  disabled?: boolean;
  onClick: () => void;
};

/** 圆形播放键：外观见 play-button.module.css；行为（提示、提交中、停用）同 Button。 */
export function PlayButton({ label, playing = false, size, tone, tooltip, busy = false, disabled = false, onClick }: PlayButtonProps) {
  const Icon = playing ? Pause : Play;
  return (
    <span className={cx(styles.root, styles[size], styles[tone])} data-play={playing ? undefined : ""}>
      <Button variant="icon" icon={<Icon size={iconSize[size]} fill="currentColor" />} label={label} {...(tooltip === undefined ? {} : { tooltip })} busy={busy} disabled={disabled} onClick={onClick} />
    </span>
  );
}
