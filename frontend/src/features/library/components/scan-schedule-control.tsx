import { failureOf } from "../../../shared/api";
import { Clock } from "lucide-react";
import { Button, ProcessRow, Switch, ToastButton, useResultToast, VisuallyHidden } from "../../../shared/ui";
import type { ScanScheduleDTO } from "../api/decoders";
import { useSaveScanSchedule, useScanSchedule } from "../hooks/use-scan-schedule";
import styles from "./scan-schedule-control.module.css";

const hours = Array.from({ length: 24 }, (_, hour) => hour);

/** “全库处理”表里的“每天自动扫描”一行：现状是开着时选整点、关着时写“关闭”，开关在行尾；改动立即保存。 */
export function ScanScheduleControl() {
  const schedule = useScanSchedule();
  if (schedule.data !== undefined) return <ScheduleRow saved={schedule.data} />;
  return (
    <ProcessRow
      icon={<Clock size={16} />}
      name="每天自动扫描"
      status={schedule.isError ? "无法读取" : "正在读取…"}
      action={schedule.isError ? <Button variant="outline" onClick={() => void schedule.refetch()}>重试</Button> : undefined}
    />
  );
}

/** 保存中显示正在保存的值；失败时回到服务器上的值，弹出提示并可用同样的值重试。 */
function ScheduleRow({ saved }: { saved: ScanScheduleDTO }) {
  const save = useSaveScanSchedule();
  const shown = save.isPending ? save.variables : saved;
  const change = (next: Partial<ScanScheduleDTO>) => save.mutate({ ...shown, ...next });
  const failure = save.isError ? failureOf(save.error) : null;
  const requestId = failure === null || failure.kind === "aborted" || failure.requestId === "" ? null : failure.requestId;
  useResultToast(failure, () =>
    save.isError ? { key: "scan-schedule", tone: "error", message: "自动扫描的设置没保存上。", requestId, action: <ToastButton onClick={() => save.mutate(save.variables)}>重试</ToastButton> } : null,
  );

  return (
    <ProcessRow
      icon={<Clock size={16} />}
      name="每天自动扫描"
      status={
        shown.enabled ? (
          <label className={styles.hour}>
            <VisuallyHidden>自动扫描时间</VisuallyHidden>
            <select value={shown.hour} onChange={(event) => change({ hour: Number(event.target.value) })}>
              {hours.map((hour) => (
                <option key={hour} value={hour}>
                  {hour}:00
                </option>
              ))}
            </select>
          </label>
        ) : (
          "关闭"
        )
      }
      action={<Switch aria-label="每天自动扫描" checked={shown.enabled} onChange={(enabled) => change({ enabled })} />}
    />
  );
}
