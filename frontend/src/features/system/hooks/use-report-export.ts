import { useMutation } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { fetchDiagnostics } from "../api/endpoints";
import type { ReportText } from "../api/decoders";

/** 能写剪贴板时复制（粘进 issue 的代码块）；经 http 局域网地址打开时浏览器不给剪贴板，改为下载文件。 */
export type ReportDelivery = "copy" | "download";

/** 实际完成的方式；tooLong 是准备复制、但内容超过上限改为下载。 */
export type ReportExportResult = { delivery: ReportDelivery; tooLong: boolean };

export type ReportExport = {
  delivery: ReportDelivery;
  /** 刚复制或下载完成时是实际的方式（图标换成对勾），两秒后复原为 null。 */
  done: ReportDelivery | null;
  pending: boolean;
  error: unknown;
  run: () => void;
};
export type DiagnosticsExport = ReportExport;

type ReportExportOptions = {
  fetch: () => Promise<ReportText>;
  /** 下载时的文件名前缀，后接生成时间。 */
  filename: string;
  onDone?: (result: ReportExportResult) => void;
  onError?: (error: unknown) => void;
};

const DONE_MS = 2000;
/** GitHub issue 正文上限 65536 字符，留出模板其余内容的余量：包好的文本超过这个长度就改为下载。 */
export const CLIPBOARD_LIMIT = 60000;

function canCopy(): boolean {
  return typeof navigator !== "undefined" && navigator.clipboard !== undefined && window.isSecureContext;
}

const fenced = (report: ReportText) => `\`\`\`json\n${report.text}\n\`\`\`\n`;

function download(report: ReportText, filename: string) {
  const url = URL.createObjectURL(new Blob([report.text], { type: "application/json" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = `${filename}-${report.generatedAt.replaceAll(":", "-")}.json`;
  link.click();
  URL.revokeObjectURL(url);
}

class TooLong extends Error {}

/**
 * 复制要在点击的同一刻调用剪贴板：Safari 在 await 之后不再允许写入，所以把“读取报告”作为 ClipboardItem 的 Promise 交出去。
 * 长度要等报告到了才知道：超长时让交给剪贴板的 Promise 拒绝，与剪贴板被拒（权限、焦点离开页面）一样退回下载。
 * 浏览器没有 ClipboardItem 时先读再写。
 */
async function copy(fetch: () => Promise<ReportText>, filename: string): Promise<ReportExportResult> {
  const report = fetch();
  try {
    if (typeof ClipboardItem === "function") {
      const blob = report.then((value) => {
        const text = fenced(value);
        if (text.length > CLIPBOARD_LIMIT) throw new TooLong();
        return new Blob([text], { type: "text/plain" });
      });
      // 剪贴板可能先拒绝、不再等 blob；读取失败由下面 await report 报告，这里只标记已处理。
      blob.catch(() => undefined);
      await navigator.clipboard.write([new ClipboardItem({ "text/plain": blob })]);
    } else {
      const text = fenced(await report);
      if (text.length > CLIPBOARD_LIMIT) throw new TooLong();
      await navigator.clipboard.writeText(text);
    }
    return { delivery: "copy", tooLong: false };
  } catch (error) {
    // 读取失败照常报错；超长或剪贴板本身拒绝时改为下载。
    const value = await report;
    const tooLong = fenced(value).length > CLIPBOARD_LIMIT;
    if (!tooLong && !(error instanceof DOMException)) throw error;
    download(value, filename);
    return { delivery: "download", tooLong };
  }
}

/** 读取一份报告并复制成 ```json 代码块；不能复制或超长时下载为文件。关于页的诊断信息与专辑页的整理信息共用。 */
export function useReportExport({ fetch, filename, onDone, onError }: ReportExportOptions): ReportExport {
  const delivery: ReportDelivery = canCopy() ? "copy" : "download";
  // 实际完成的方式：剪贴板被拒或超长时虽然准备复制，结果是下载，提示要照实说。
  const [done, setDone] = useState<ReportDelivery | null>(null);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const mutation = useMutation({
    mutationFn: async (): Promise<ReportExportResult> => {
      if (delivery === "copy") return copy(fetch, filename);
      download(await fetch(), filename);
      return { delivery: "download", tooLong: false };
    },
    onSuccess: (result) => {
      setDone(result.delivery);
      window.clearTimeout(timer.current);
      timer.current = window.setTimeout(() => setDone(null), DONE_MS);
      onDone?.(result);
    },
    onError: (error) => onError?.(error),
  });
  return {
    delivery,
    done,
    pending: mutation.isPending,
    error: mutation.error,
    run: () => {
      if (!mutation.isPending) mutation.mutate();
    },
  };
}

const fetchDiagnosticsReport = () => fetchDiagnostics().then((response) => response.data);

/** 设置 › 关于里的“复制诊断信息”。 */
export function useDiagnosticsExport(): ReportExport {
  return useReportExport({ fetch: fetchDiagnosticsReport, filename: "roomusic-diagnostics" });
}
