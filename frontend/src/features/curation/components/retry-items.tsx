import { RotateCcw } from "lucide-react";
import { useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, FailureNotice, Pagination, QueryContent, Skeleton } from "../../../shared/ui";
import { shelvedReasonText } from "../curation-text";
import { useRetryCuration, useShelvedItems } from "../hooks/use-match-decisions";
import styles from "./curation-sections.module.css";

/** 模型判断的搁置项列表：逐项重试；全部放回重新判断在“曲库 › 目录与扫描 › 全库处理”。 */
export function ShelvedItems() {
  const [page, setPage] = useState(1);
  const query = useShelvedItems(page);
  const retry = useRetryCuration();
  const submit = (target: string) => retry.mutate(target, { onSuccess: () => setPage(1) });
  return (
    <QueryContent query={query} loading={<Skeleton label="正在加载搁置项" lines={2} />}>
      {({ items, pagination }) => (
        <>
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
