import { Check, CircleAlert, Clock3, Radio } from "lucide-react";
import { Button, type MenuAction, useMenu, useTooltip } from "../../../shared/ui";
import { pollIntervalMinutes, type RootListItemDTO } from "../api/decoders";
import { useSaveRootScanInterval } from "../hooks/use-root-scan-interval";
import styles from "./root-watch-mode.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** 间隔的说法：15 → 每 15 分钟，60 → 每小时，240 → 每 4 小时，1440 → 每天。 */
export function pollIntervalText(minutes: number): string {
  const m = messagesFor(libraryMessages);
  if (minutes === 1440) return m.daily;
  if (minutes === 60) return m.hourly;
  if (minutes % 60 === 0) return m.everyHours(minutes / 60);
  return m.everyMinutes(minutes);
}

/**
 * 目录行里的监听方式。实时监听只是一个图标，说明在悬停提示与读屏名里；定时扫描是时钟图标按钮，点开选间隔，选中立即保存。
 * 停用的目录、首次完整扫描之前（方式还没定）不显示。保存中显示正在保存的值；失败时旁边出现提示图标，点按用同样的值重试。
 */
export function RootWatchMode({ root }: { root: RootListItemDTO }) {
  const m = useMessages(libraryMessages);
  const save = useSaveRootScanInterval();
  const realtimeTip = useTooltip(m.realtimeTooltip);
  const shown = save.isPending ? save.variables.minutes : root.poll_interval_minutes;
  const text = pollIntervalText(shown);
  const actions: MenuAction[] = pollIntervalMinutes.map((minutes) => ({
    id: String(minutes),
    label: pollIntervalText(minutes),
    group: m.scanInterval,
    icon: minutes === shown ? <Check size={16} /> : <span className={styles.blank} />,
    onSelect: () => {
      if (minutes !== shown) save.mutate({ id: root.id, minutes });
    },
  }));
  const menu = useMenu({ label: m.scanInterval, actions });

  if (root.status !== "active" || root.scan_watch_mode === null) return null;
  if (root.scan_watch_mode === "realtime") {
    return (
      <>
        <span className={styles.realtime} role="img" aria-label={m.realtimeTooltip} {...realtimeTip.triggerProps}>
          <Radio size={16} aria-hidden="true" />
        </span>
        {realtimeTip.tooltip}
      </>
    );
  }
  return (
    <span className={styles.scheduled}>
      {save.isError ? (
        <Button
          variant="icon"
          icon={<CircleAlert size={16} className={styles.failed} />}
          label={m.intervalSaveFailed}
          onClick={() => save.mutate(save.variables)}
        />
      ) : null}
      <Button
        {...menu.triggerProps}
        variant="icon"
        icon={<Clock3 size={16} />}
        label={m.scheduledWith(text)}
        tooltip={m.cannotWatch(text)}
      />
      {menu.menu}
    </span>
  );
}
