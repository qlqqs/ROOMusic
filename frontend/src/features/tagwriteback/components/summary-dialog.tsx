import { useId } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, Skeleton } from "../../../shared/ui";
import type { TagRunDTO } from "../api/decoders";
import type { TagScope } from "../api/endpoints";
import { useStartTagRun, useTagSummary } from "../hooks/use-tag-writeback";
import { fieldName, fieldNames, skipReason, skipReasons, tagWritebackMessages } from "../messages";
import { useMessages } from "../../../shared/i18n";
import { formatCount } from "../../../shared/lib/number";
import { startFailureMessages } from "./run-text";
import styles from "./summary-dialog.module.css";

type SummaryDialogProps = {
  /** 要写入的范围；null 时对话框关着。 */
  scope: TagScope | null;
  /** 范围的名字，写在标题下面（整个曲库、目录名、专辑列表的筛选）。 */
  scopeName: string;
  onClose: () => void;
  onStarted: (run: TagRunDTO) => void;
};

/**
 * 开始批量写入前的汇总：范围里有多少张专辑、多少个文件要改，各标签要改的文件数，跳过的原因与数目。
 * 汇总只读资料库，不读文件；写入时以文件实际为准，已一致的计为“已一致”。确认后在后台写入，对话框关掉。
 */
export function SummaryDialog({ scope, scopeName, onClose, onStarted }: SummaryDialogProps) {
  const m = useMessages(tagWritebackMessages);
  const names = useMessages(fieldNames);
  const reasons = useMessages(skipReasons);
  const titleId = useId();
  const summary = useTagSummary(scope);
  const start = useStartTagRun();
  // 每次打开都重新汇总：读到之前不显示上一次的数字，也不能确认。
  const data = summary.isFetching ? undefined : summary.data;
  const fields = data === undefined ? [] : Object.entries(data.fields).sort((a, b) => b[1] - a[1]);
  const skipped = data === undefined ? [] : Object.entries(data.skipped).sort((a, b) => b[1] - a[1]);
  const close = () => {
    start.reset();
    onClose();
  };
  return (
    <ModalDialog open={scope !== null} titleId={titleId} onRequestClose={close} size="md">
      <DialogHeader titleId={titleId} title={m.writeTags} description={scopeName} onClose={close} />
      <DialogBody>
        {start.isError ? <FailureNotice error={start.error} context="write" title={m.startFailed} messages={startFailureMessages()} /> : null}
        {summary.isError ? <FailureNotice error={summary.error} context="read" title={m.summaryFailed} /> : null}
        {data === undefined ? (
          summary.isError ? null : <Skeleton label={m.writeTags} lines={4} />
        ) : (
          <>
            <div className={styles.numbers}>
              <Figure value={data.releases} unit={m.summaryAlbums} />
              <Figure value={data.changed_files} unit={m.summaryFiles} />
              {data.unchanged_files > 0 ? <Figure value={data.unchanged_files} unit={m.summaryUnchanged} muted /> : null}
            </div>
            {fields.length === 0 ? null : (
              <section className={styles.block}>
                <h3 className={styles.blockTitle}>{m.fieldsBlock}</h3>
                <dl className={styles.list}>
                  {fields.map(([field, count]) => (
                    <div key={field} className={styles.item}>
                      <dt>{fieldName(names, field)}</dt>
                      <dd>{m.fieldFiles(count)}</dd>
                    </div>
                  ))}
                </dl>
              </section>
            )}
            {skipped.length === 0 ? null : (
              <section className={styles.block}>
                <h3 className={styles.blockTitle}>{m.skippedBlock}</h3>
                <dl className={styles.list}>
                  {skipped.map(([reason, count]) => (
                    <div key={reason} className={styles.item}>
                      <dt className={styles.skipped}>{skipReason(reasons, reason)}</dt>
                      <dd>{m.skippedCount(count)}</dd>
                    </div>
                  ))}
                </dl>
              </section>
            )}
          </>
        )}
      </DialogBody>
      <DialogFooter notes={data !== undefined && data.changed_files === 0 ? m.nothingToWrite : undefined}>
        <Button variant="secondary" onClick={close}>
          {m.cancel}
        </Button>
        <Button
          variant="primary"
          busy={start.isPending}
          disabled={data === undefined || data.changed_files === 0}
          onClick={() => {
            if (scope === null) return;
            start.mutate({ kind: "write", target: scope }, { onSuccess: (response) => onStarted(response.data.run) });
          }}
        >
          {m.startWrite}
        </Button>
      </DialogFooter>
    </ModalDialog>
  );
}

function Figure({ value, unit, muted = false }: { value: number; unit: string; muted?: boolean }) {
  return (
    <span className={muted ? styles.mutedNumber : undefined}>
      <span className={styles.value}>{formatCount(value)}</span>
      <span className={styles.unit}>{unit}</span>
    </span>
  );
}
