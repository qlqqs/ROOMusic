import { useNavigate } from "@tanstack/react-router";
import { Tags } from "lucide-react";
import { useState } from "react";
import { Button, ToastButton, useToast } from "../../../shared/ui";
import { useTagLatest } from "../hooks/use-tag-writeback";
import { tagWritebackMessages } from "../messages";
import { useMessages } from "../../../shared/i18n";
import { filterScopeText } from "./run-text";
import { SummaryDialog } from "./summary-dialog";

/**
 * 专辑列表工具条末尾的图标（只有管理员看到）：把当前列出的专辑（全部或需要关注，加上筛选词）写入文件标签。
 * 先弹出汇总，确认后在后台写；开始后的提示带“查看进度”，去全库处理那一行。已有一批在写时图标停用，悬停写原因。
 */
export function AlbumListTagWriteback({ q, attention }: { q: string | undefined; attention: "required" | undefined }) {
  const m = useMessages(tagWritebackMessages);
  const latest = useTagLatest();
  const [open, setOpen] = useState(false);
  const toast = useToast();
  const navigate = useNavigate();
  const busy = latest.data?.current != null;
  return (
    <>
      <Button variant="icon" icon={<Tags size={16} />} label={m.listWrite} tooltip={busy ? m.listBusy : m.listWrite} disabled={busy} onClick={() => setOpen(true)} />
      <SummaryDialog
        scope={open ? { type: "filter", ...(q === undefined ? {} : { q }), ...(attention === undefined ? {} : { attention }) } : null}
        scopeName={filterScopeText(q, attention)}
        onClose={() => setOpen(false)}
        onStarted={(run) => {
          setOpen(false);
          toast.show({
            tone: "success",
            message: m.started(run.total_files),
            action: <ToastButton onClick={() => void navigate({ to: "/settings/library" })}>{m.viewProgress}</ToastButton>,
          });
        }}
      />
    </>
  );
}
