import { RotateCcw } from "lucide-react";
import { useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, Pagination, QueryContent, Skeleton, useMutationToast } from "../../../shared/ui";
import { shelvedReasonText } from "../curation-text";
import { useRetryCuration, useShelvedItems } from "../hooks/use-match-decisions";
import styles from "./curation-sections.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 模型判断的搁置项列表：逐项重试；全部放回重新判断在“曲库 › 目录与扫描 › 全库处理”。 */
export function ShelvedItems() {
  const m = useMessages(curationMessages);
  const [page, setPage] = useState(1);
  const query = useShelvedItems(page);
  const retry = useRetryCuration();
  useMutationToast(retry, {});
  const submit = (target: string) => retry.mutate(target, { onSuccess: () => setPage(1) });
  return (
    <QueryContent query={query} loading={<Skeleton label={m.loadingShelved} lines={2} />}>
      {({ items, pagination }) => (
        <>
          <ul className={styles.linkList}>
            {items.map(item => (
              <li key={item.id}>
                <strong>{item.title || m.untitled}</strong> · {item.artist} · {shelvedReasonText(item.reason, item.detail)} · <time dateTime={item.shelved_at}>{formatDateTime(item.shelved_at)}</time>
                <Button variant="icon" icon={<RotateCcw size={16} />} label={m.retryItem(item.title)} disabled={retry.isPending} onClick={() => submit(item.id)} />
              </li>
            ))}
          </ul>
          <Pagination label={m.shelvedPagination} page={page} pageCount={Math.ceil(pagination.total / pagination.page_size)}
            renderLink={(next, props) => <button type="button" className={props.className} onClick={() => setPage(next)}>{props.children}</button>} />
        </>
      )}
    </QueryContent>
  );
}
