import { MoreHorizontal } from "lucide-react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { formatDateTime } from "../../../shared/lib/time";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { type Column, DataTable, MenuButton, Pagination, QueryContent, SettingsGroup, Skeleton } from "../../../shared/ui";
import type { CurationBatchDTO } from "../api/decoders";
import { useCurationBatches } from "../hooks/use-curation";
import { useScopeRevert } from "../hooks/use-scope-revert";
import { ScopeRevertDialog, ScopeRevertResult, type ScopeRevertTarget } from "./scope-revert-dialog";
import styles from "./curation-sections.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/**
 * “批次”卡片：后台的一段连续工作是一批，最新的在前；每行写开始时间、改动数与已撤销数，行尾菜单查看此批次的修改（操作记录按批次筛选）或撤销此批次。
 * 页码来自 URL（batch_page）：越界时用替换历史的方式回到末页。模型层上线之前所有批次都是程序层的，所以不显示“层”这一列。
 */
export function CurationBatchesSection({ page, refresh }: { page: number; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const batches = useCurationBatches(page);
  const revert = useScopeRevert(refresh);
  const navigate = useNavigate();
  const [target, setTarget] = useState<ScopeRevertTarget | null>(null);

  const pagination = batches.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !batches.isPlaceholderData,
    onOutOfRange: (lastPage) =>
      void navigate({ to: "/settings/library", search: (previous) => ({ ...previous, tab: "records", log: "batches", batch_page: lastPage > 1 ? lastPage : undefined }), replace: true }),
  });

  const askRevert = (batch: CurationBatchDTO) => {
    revert.reset();
    setTarget({ scope: { kind: "batch", id: batch.id }, openedAt: batch.opened_at, remaining: batch.operations - batch.reverted, ongoing: batch.closed_at === null });
  };

  const columns: Column<CurationBatchDTO>[] = [
    { id: "opened", header: m.startTime, rowHeader: true, cell: (batch) => formatDateTime(batch.opened_at) },
    { id: "state", header: m.state, cell: (batch) => (batch.closed_at === null ? m.inProgress : batch.reverted >= batch.operations && batch.operations > 0 ? m.allReverted : m.ended) },
    { id: "operations", header: m.changes, numeric: true, cell: (batch) => formatCount(batch.operations) },
    { id: "reverted", header: m.reverted, numeric: true, cell: (batch) => formatCount(batch.reverted) },
    {
      id: "actions",
      header: m.actions,
      hideLabelWhenStacked: true,
      cell: (batch) => (
        <MenuButton
          label={m.batchActions(formatDateTime(batch.opened_at))}
          iconOnly
          icon={<MoreHorizontal size={18} />}
          actions={[
            { id: "view", label: m.viewBatchChanges, onSelect: () => void navigate({ to: "/settings/operations", search: { batch: batch.id } }) },
            {
              id: "revert",
              label: m.revertBatch,
              danger: true,
              disabled: batch.operations === 0 || batch.reverted >= batch.operations,
              onSelect: () => askRevert(batch),
            },
          ]}
        />
      ),
    },
  ];

  const data = batches.data;
  const listed = data !== undefined && !outOfRange && data.pagination.total > 0 ? data : null;
  return (
    <SettingsGroup
      title={m.batches}
      footer={
        <>
          <ScopeRevertResult state={revert.state} />
          <div className={styles.footerRow}>
            <Link to="/settings/operations" search={{ source: "curation" }}>
              {m.viewAllAutoChanges}
            </Link>
            {listed === null ? null : (
              <Pagination
                label={m.batchPagination}
                align="end"
                page={listed.pagination.page}
                pageCount={pageCountOf(listed.pagination.total, listed.pagination.page_size)}
                renderLink={(targetPage, props) => (
                  <Link activeOptions={{ exact: true }} to="/settings/library" search={(previous) => ({ ...previous, tab: "records", log: "batches", batch_page: targetPage > 1 ? targetPage : undefined })} {...props} />
                )}
              />
            )}
          </div>
        </>
      }
    >
      <QueryContent query={batches} loading={<Skeleton label={m.loadingBatches} lines={3} />}>
        {(page) =>
          outOfRange ? (
            <Skeleton label={m.loadingBatches} lines={3} />
          ) : page.pagination.total === 0 ? (
            <p>{m.noBatches}</p>
          ) : (
            <div aria-busy={batches.isPlaceholderData}>
              <DataTable caption={m.batchesCaption} columns={columns} rows={page.items} rowKey={(batch) => batch.id} />
            </div>
          )
        }
      </QueryContent>
      <ScopeRevertDialog
        target={target}
        state={revert.state}
        onConfirm={() => {
          if (target !== null) revert.start(target.scope);
        }}
        onResume={revert.resume}
        onCancel={() => {
          setTarget(null);
          if (revert.state.phase !== "running") revert.reset();
        }}
      />
    </SettingsGroup>
  );
}
