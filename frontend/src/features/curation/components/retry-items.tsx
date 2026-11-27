import { ListRestart, RotateCcw } from "lucide-react";
import { useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, FailureNotice, Pagination, QueryContent, Skeleton } from "../../../shared/ui";
import { shelvedReasonText } from "../curation-text";
import { useRetryCuration, useShelvedItems } from "../hooks/use-match-decisions";
import styles from "./curation-sections.module.css";

export function RecheckAllButton({ count }: { count: number }) {
  const [open, setOpen] = useState(false);
  const retry = useRetryCuration();
  return (
    <>
      <Button variant="icon" icon={<ListRestart size={16} />} label="全部重新查询" disabled={count === 0} onClick={() => { retry.reset(); setOpen(true); }} />
      <ConfirmDialog open={open} title="全部重新查询？" confirmLabel="重新查询" pending={retry.isPending}
        error={retry.isError ? <FailureNotice error={retry.error} context="write" /> : undefined}
        onCancel={() => setOpen(false)} onConfirm={() => retry.mutate("releases", { onSuccess: () => setOpen(false) })}>
        <p>将重新查询 {count} 张专辑，已匹配的不动。</p>
      </ConfirmDialog>
      {retry.isSuccess ? <span role="status">已排队 {retry.data.data.count} 张</span> : null}
    </>
  );
}

export function ShelvedItems() {
  const [page, setPage] = useState(1);
  const query = useShelvedItems(page);
  const retry = useRetryCuration();
  const submit = (target: string) => retry.mutate(target, { onSuccess: () => setPage(1) });
  return (
    <QueryContent query={query} loading={<Skeleton label="正在加载搁置项" lines={2} />}>
      {({ items, pagination }) => (
        <>
          <Button variant="icon" icon={<ListRestart size={16} />} label="重试全部搁置项" disabled={retry.isPending || pagination.total === 0} onClick={() => submit("shelved")} />
          <ul className={styles.linkList}>
            {items.map(item => (
              <li key={item.id}>
                <strong>{item.title || "（无标题）"}</strong> · {item.artist} · {shelvedReasonText(item.reason, item.detail)} · <time dateTime={item.shelved_at}>{formatDateTime(item.shelved_at)}</time>
                <Button variant="icon" icon={<RotateCcw size={16} />} label={`重试：${item.title}`} disabled={retry.isPending} onClick={() => submit(item.id)} />
              </li>
            ))}
          </ul>
          <Pagination label="搁置项分页" page={page} pageCount={Math.ceil(pagination.total / pagination.page_size)}
            renderLink={(next, props) => <button type="button" className={props.className} onClick={() => setPage(next)}>{props.children}</button>} />
          {retry.isError ? <FailureNotice error={retry.error} context="write" /> : null}
        </>
      )}
    </QueryContent>
  );
}
