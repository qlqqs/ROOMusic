import { Square, Tags } from "lucide-react";
import { useState } from "react";
import { Button, ConfirmDialog, FailureNotice, Meter, ProcessAction, ProcessRow, useMutationToast, useToast } from "../../../shared/ui";
import { useRoots } from "../../library";
import type { TagRunDTO } from "../api/decoders";
import type { TagScope } from "../api/endpoints";
import { useCancelTagRun, useStartTagRun, useTagLatest } from "../hooks/use-tag-writeback";
import { tagWritebackMessages } from "../messages";
import { useMessages } from "../../../shared/i18n";
import { finishedText, scopeText, startFailureMessages, waitingText } from "./run-text";
import { SummaryDialog } from "./summary-dialog";
import styles from "./tag-writeback-row.module.css";

/**
 * “全库处理”表里的写入文件标签（排在全库重扫之后）：下拉选整个曲库或某个已允许写入的目录，“开始”先弹出汇总，确认后在后台写。
 * 正在写入或恢复时现状是进度（等扫描时写原因），操作换成停止；写完的那一批留着结果，能恢复时现状后面有“恢复这批”。
 * 还没有允许写入的目录时“开始”停用。同一时间只有一批在写（单张专辑的写入也算）。
 */
export function TagWritebackRow() {
  const m = useMessages(tagWritebackMessages);
  const roots = useRoots();
  const latest = useTagLatest();
  const [scope, setScope] = useState<{ target: TagScope; name: string } | null>(null);
  const [restoring, setRestoring] = useState<TagRunDTO | null>(null);
  const toast = useToast();
  const allowed = (roots.data ?? []).filter((root) => root.status === "active" && root.tag_writeback_enabled);
  const current = latest.data?.current ?? null;
  const last = latest.data?.last_batch ?? null;
  const noRoot = roots.data !== undefined && allowed.length === 0;

  const status =
    current !== null ? <Progress run={current} /> : last !== null ? <Finished run={last} note={noRoot ? m.noAuthorizedRoot : null} onRestore={() => setRestoring(last)} /> : noRoot ? m.noAuthorizedRoot : null;
  const action =
    current !== null ? (
      <StopRun run={current} />
    ) : (
      <ProcessAction
        key={allowed.map((root) => root.id).join(",")}
        label={m.scopeLabel}
        disabled={noRoot}
        options={[
          { value: "", label: m.wholeLibrary, tooltip: noRoot ? m.noAuthorizedRootTip : m.startTip },
          ...allowed.map((root) => ({ value: root.id, label: root.name, tooltip: m.startTip })),
        ]}
        onStart={(value) => {
          const root = allowed.find((item) => item.id === value);
          setScope(root === undefined ? { target: { type: "library" }, name: m.wholeLibrary } : { target: { type: "root", root_id: root.id }, name: m.rootScope(root.name) });
        }}
      />
    );
  return (
    <ProcessRow icon={<Tags size={16} />} name={m.rowName} status={status} action={action}>
      <SummaryDialog
        scope={scope?.target ?? null}
        scopeName={scope?.name ?? ""}
        onClose={() => setScope(null)}
        onStarted={(run) => {
          setScope(null);
          toast.show({ tone: "success", message: m.started(run.total_files) });
        }}
      />
      <RestoreBatchDialog run={restoring} onClose={() => setRestoring(null)} />
    </ProcessRow>
  );
}

/** 进行中：正在写入（或恢复、等扫描结束）、进度条、已处理 / 总数。 */
function Progress({ run }: { run: TagRunDTO }) {
  const m = useMessages(tagWritebackMessages);
  const label = run.waiting !== null ? waitingText(run.waiting) : run.kind === "restore" ? m.runningRestore : m.runningWrite;
  const scope = scopeText(run);
  return (
    <span className={styles.progress}>
      <span>{scope === null ? label : m.scopePrefix(scope, label)}</span>
      <span className={styles.meter}>
        <Meter thin label={m.progressLabel} value={run.total_files === 0 ? null : run.processed_files} max={run.total_files} valueText={m.progressText(run.processed_files, run.total_files)} />
      </span>
      <span className={styles.count}>{m.progressText(run.processed_files, run.total_files)}</span>
    </span>
  );
}

/** 上一批的结果；后来撤销了全部目录的授权时，后面写上“还没有允许写入的目录”，说明“开始”为什么停用。 */
function Finished({ run, note, onRestore }: { run: TagRunDTO; note: string | null; onRestore: () => void }) {
  const m = useMessages(tagWritebackMessages);
  const scope = scopeText(run);
  const text = finishedText(run);
  return (
    <span className={styles.finished}>
      <span>{scope === null ? text : m.scopePrefix(scope, text)}</span>
      {run.restorable ? (
        <button type="button" className={styles.link} onClick={onRestore}>
          {m.restoreBatch}
        </button>
      ) : null}
      {note === null ? null : <span className={styles.note}>{note}</span>}
    </span>
  );
}

function StopRun({ run }: { run: TagRunDTO }) {
  const m = useMessages(tagWritebackMessages);
  const cancel = useCancelTagRun();
  useMutationToast(cancel, { failure: { title: m.stopFailed } });
  const label = run.kind === "restore" ? m.stopRestore : m.stop;
  return <Button variant="icon" icon={<Square size={14} fill="currentColor" />} label={label} busy={cancel.isPending} onClick={() => cancel.mutate(run.id)} />;
}

/** 整批恢复：按那一次写入恢复，确认框写文件数。 */
function RestoreBatchDialog({ run, onClose }: { run: TagRunDTO | null; onClose: () => void }) {
  const m = useMessages(tagWritebackMessages);
  const start = useStartTagRun();
  const close = () => {
    start.reset();
    onClose();
  };
  return (
    <ConfirmDialog
      open={run !== null}
      title={m.restoreBatchQuestion}
      confirmLabel={m.restoreBatchConfirm}
      pending={start.isPending}
      error={start.isError ? <FailureNotice error={start.error} context="write" title={m.restoreStartFailed} messages={startFailureMessages()} /> : undefined}
      onCancel={close}
      onConfirm={() => {
        if (run !== null) start.mutate({ kind: "restore", target: { type: "run", run_id: run.id } }, { onSuccess: close });
      }}
    >
      <p>{m.restoreBatchBody(run?.restorable_files ?? 0)}</p>
    </ConfirmDialog>
  );
}
