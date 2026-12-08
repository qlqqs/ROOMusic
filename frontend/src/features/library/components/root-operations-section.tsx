import { CircleCheck, CircleX } from "lucide-react";
import { useMemo } from "react";
import { formatDateTime, UNKNOWN_TIME } from "../../../shared/lib/time";
import { type Column, DataTable, QueryContent, SettingsGroup, Skeleton, StatusTag } from "../../../shared/ui";
import type { RootOperationDTO } from "../api/decoders";
import { useRootOperations } from "../hooks/use-root-operations";
import { useRoots } from "../hooks/use-roots";
import { rootOperationErrorFallback, rootOperationErrorMessages } from "./root-messages";
import styles from "./root-operations-section.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

const operationLabels: Record<RootOperationDTO["operation"], string> = {
  get create() { return messagesFor(libraryMessages).opCreate; },
  get disable() { return messagesFor(libraryMessages).opDisable; },
  get restore() { return messagesFor(libraryMessages).opRestore; },
  get exclude() { return messagesFor(libraryMessages).opExclude; },
  get unexclude() { return messagesFor(libraryMessages).opUnexclude; },
  get relocate() { return messagesFor(libraryMessages).opRelocate; },
  get remove() { return messagesFor(libraryMessages).opRemove; },
};

/** 后端最多返回最近 100 条；达到上限时提示这不是全部历史。 */
const OPERATION_LIMIT = 100;

/**
 * 扫描目录页的“目录操作记录”卡片（页面最后一组）：目录的新增、停用、恢复、移除、改路径与不扫描的子文件夹的增删，最新的在前。这是目录管理记录，不是通用审批或回滚点。
 * 失败的记录在结果旁用一句话说明原因，不显示错误码。
 */
export function RootOperationsSection() {
  const m = useMessages(libraryMessages);
  const operations = useRootOperations();
  // 与“音乐目录”区段共用同一个缓存条目，不会多一次请求。
  const roots = useRoots();
  const names = useMemo(() => new Map((roots.data ?? []).map((root) => [root.id, root.name])), [roots.data]);

  const columns: Column<RootOperationDTO>[] = [
    { id: "time", header: m.time, cell: (item) => formatDateTime(item.created_at) },
    // 目录还在时用列表里的当前名字（改过路径也是新名字）；已移除的目录用记录里保存的名字。
    { id: "root", header: m.folders, cell: (item) => (item.root_id === undefined ? undefined : names.get(item.root_id)) ?? item.root_name ?? UNKNOWN_TIME },
    { id: "operation", header: m.operation, cell: (item) => operationLabels[item.operation] },
    {
      id: "status",
      header: m.result,
      cell: (item) =>
        item.status === "succeeded" ? (
          <StatusTag tone="neutral" icon={<CircleCheck size={14} />}>
            {m.succeeded}
          </StatusTag>
        ) : (
          <span className={styles.failed}>
            <StatusTag tone="outline" icon={<CircleX size={14} />}>
              {m.failed}
            </StatusTag>
            <span>{(item.error_code === undefined ? undefined : rootOperationErrorMessages[item.error_code]) ?? rootOperationErrorFallback()}</span>
          </span>
        ),
    },
  ];

  const limited = (operations.data?.length ?? 0) >= OPERATION_LIMIT;
  return (
    <SettingsGroup title={m.rootOperations} footer={limited ? <p className={styles.note}>{m.onlyRecentRecords(OPERATION_LIMIT)}</p> : null}>
      <QueryContent query={operations} loading={<Skeleton label={m.loadingRootOperations} lines={3} />}>
        {(items) =>
          items.length === 0 ? <p>{m.noRootOperations}</p> : <DataTable caption={m.rootOperations} columns={columns} rows={items} rowKey={(item) => item.id} />
        }
      </QueryContent>
    </SettingsGroup>
  );
}
