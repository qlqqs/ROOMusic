import { failureOf } from "../../../shared/api";
import { Clock } from "lucide-react";
import { Button, ProcessRow, Switch, ToastButton, useResultToast, VisuallyHidden } from "../../../shared/ui";
import type { ScanScheduleDTO } from "../api/decoders";
import { useSaveScanSchedule, useScanSchedule } from "../hooks/use-scan-schedule";
import styles from "./scan-schedule-control.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

const hours = Array.from({ length: 24 }, (_, hour) => hour);

/** “全库处理”表里的“每天自动扫描”一行：现状是开着时选整点、关着时写“关闭”，开关在行尾；改动立即保存。 */
export function ScanScheduleControl() {
  const m = useMessages(libraryMessages);
  const schedule = useScanSchedule();
  if (schedule.data !== undefined) return <ScheduleRow saved={schedule.data} />;
  return (
    <ProcessRow
      icon={<Clock size={16} />}
      name={m.dailyScan}
      status={schedule.isError ? m.loadFailed : m.loadingEllipsis}
      action={schedule.isError ? <Button variant="outline" onClick={() => void schedule.refetch()}>{m.retry}</Button> : undefined}
    />
  );
}

/** 保存中显示正在保存的值；失败时回到服务器上的值，弹出提示并可用同样的值重试。 */
function ScheduleRow({ saved }: { saved: ScanScheduleDTO }) {
  const m = useMessages(libraryMessages);
  const save = useSaveScanSchedule();
  const shown = save.isPending ? save.variables : saved;
  const change = (next: Partial<ScanScheduleDTO>) => save.mutate({ ...shown, ...next });
  const failure = save.isError ? failureOf(save.error) : null;
  const requestId = failure === null || failure.kind === "aborted" || failure.requestId === "" ? null : failure.requestId;
  useResultToast(failure, () =>
    save.isError ? { key: "scan-schedule", tone: "error", message: m.scheduleSaveFailed, requestId, action: <ToastButton onClick={() => save.mutate(save.variables)}>{m.retry}</ToastButton> } : null,
  );

  return (
    <ProcessRow
      icon={<Clock size={16} />}
      name={m.dailyScan}
      status={
        shown.enabled ? (
          <label className={styles.hour}>
            <VisuallyHidden>{m.scanTime}</VisuallyHidden>
            <select value={shown.hour} onChange={(event) => change({ hour: Number(event.target.value) })}>
              {hours.map((hour) => (
                <option key={hour} value={hour}>
                  {hour}:00
                </option>
              ))}
            </select>
          </label>
        ) : (
          m.off
        )
      }
      action={<Switch aria-label={m.dailyScan} checked={shown.enabled} onChange={(enabled) => change({ enabled })} />}
    />
  );
}
