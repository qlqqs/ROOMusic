import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { pageCountOf } from "../../../shared/lib/pagination";
import { formatDateTime } from "../../../shared/lib/time";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { Button, type Column, ConfirmDialog, DataTable, FailureNotice, Pagination, QueryContent, SettingsGroup, Skeleton, VisuallyHidden } from "../../../shared/ui";
import type { SuppressionDTO } from "../api/decoders";
import { suppressionSubjectName } from "../../governance";
import { isPairedIdentityMarker, suppressionTargetText, suppressionValueText } from "../curation-text";
import { useClearSuppression, useSuppressions } from "../hooks/use-curation";
import styles from "./curation-sections.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/**
 * “不再提出”卡片：撤销过的自动修改留下的标记，最新的在前；清除一条之后后台可以再次写入同一个值。
 * 封面与歌词各留两条（按内容、按外部编号），清除时一起清除，所以列表只显示按内容的那一条。值是外部来的不可信文本。
 * 目标是发行的行链接到这个发行的操作记录。页码来自 URL（marker_page）。
 */
export function SuppressionsSection({ page }: { page: number }) {
  const m = useMessages(curationMessages);
  const suppressions = useSuppressions(page);
  const clear = useClearSuppression();
  const navigate = useNavigate();
  const [target, setTarget] = useState<SuppressionDTO | null>(null);

  const pagination = suppressions.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !suppressions.isPlaceholderData,
    onOutOfRange: (lastPage) =>
      void navigate({ to: "/settings/library", search: (previous) => ({ ...previous, tab: "records", log: "markers", marker_page: lastPage > 1 ? lastPage : undefined }), replace: true }),
  });

  const columns: Column<SuppressionDTO>[] = [
    { id: "created", header: m.time, rowHeader: true, nowrap: true, cell: (item) => formatDateTime(item.created_at) },
    {
      id: "target",
      header: m.object,
      nowrap: true,
      cell: (item) =>
        item.target_type === "release" || item.target_type === "release_group_match" ? (
          <Link to="/settings/operations" search={{ release: item.target_id }}>
            {suppressionTargetText(item)}
            <VisuallyHidden>{m.activitySuffix}</VisuallyHidden>
          </Link>
        ) : item.target_type === "artist" ? (
          // 自动合并艺人的标记（M7 G）：链到这位艺人。
          <Link to="/artists/$artistId" params={{ artistId: item.target_id }}>
            {suppressionTargetText(item)}
          </Link>
        ) : (
          suppressionTargetText(item)
        ),
    },
    { id: "subject", header: m.category, nowrap: true, cell: (item) => suppressionSubjectName(item.subject, item.target_type) },
    { id: "value", header: m.value, cell: (item) => <span className={styles.untrusted}>{suppressionValueText(item)}</span> },
    {
      id: "actions",
      header: m.actions,
      hideLabelWhenStacked: true,
      nowrap: true,
      cell: (item) => (
        <Button onClick={() => setTarget(item)}>
          {m.unignore}
          <VisuallyHidden>
            {m.markerOf(formatDateTime(item.created_at), suppressionSubjectName(item.subject, item.target_type))}
          </VisuallyHidden>
        </Button>
      ),
    },
  ];

  const data = suppressions.data;
  const listed = data !== undefined && !outOfRange && data.pagination.total > 0 ? data : null;
  return (
    <SettingsGroup
      title={m.ignored}
      footer={
        listed === null ? null : (
          <Pagination
            label={m.ignoredPagination}
            align="end"
            page={listed.pagination.page}
            pageCount={pageCountOf(listed.pagination.total, listed.pagination.page_size)}
            renderLink={(targetPage, props) => (
              <Link activeOptions={{ exact: true }} to="/settings/library" search={(previous) => ({ ...previous, tab: "records", log: "markers", marker_page: targetPage > 1 ? targetPage : undefined })} {...props} />
            )}
          />
        )
      }
    >
      <p className={styles.groupNote}>{m.ignoredNote}</p>
      <QueryContent query={suppressions} loading={<Skeleton label={m.loadingIgnored} lines={3} />}>
        {(page) => {
          const rows = page.items.filter((item) => !isPairedIdentityMarker(item));
          return outOfRange ? (
            <Skeleton label={m.loadingIgnored} lines={3} />
          ) : page.pagination.total === 0 ? (
            <p>{m.noIgnored}</p>
          ) : (
            <div aria-busy={suppressions.isPlaceholderData}>
              <DataTable caption={m.ignoredCaption} columns={columns} rows={rows} rowKey={(item) => item.id} />
            </div>
          );
        }}
      </QueryContent>
      <ConfirmDialog
        open={target !== null}
        title={m.unignoreQuestion}
        confirmLabel={m.unignore}
        pending={clear.isPending}
        error={clear.isError ? <FailureNotice error={clear.error} context="write" /> : undefined}
        onCancel={() => {
          setTarget(null);
          clear.reset();
        }}
        onConfirm={() => {
          if (target === null) return;
          clear.mutate(target.id, { onSuccess: () => setTarget(null) });
        }}
      >
        {target === null ? null : (
          <p>
            {m.unignoreBodyBefore(suppressionTargetText(target), suppressionSubjectName(target.subject, target.target_type))}<span className={styles.untrusted}>{suppressionValueText(target)}</span>{m.unignoreBodyAfter}
          </p>
        )}
      </ConfirmDialog>
    </SettingsGroup>
  );
}
