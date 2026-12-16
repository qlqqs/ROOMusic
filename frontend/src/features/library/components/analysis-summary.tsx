import { AudioLines } from "lucide-react";
import { PendingStatusRow, StatusRow } from "../../../shared/ui";
import { useAnalysisProgress } from "../hooks/use-analysis-progress";
import { punct, useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

const icon = <AudioLines size={16} />;

/**
 * 概览“资料库状态”里的音频分析一行（所有成员可见，没有去处，不是链接），读后端合并后的顶层计数：响度与相似曲目向量都做完才算分析过。进行中写“已分析 X / Y 首”，右侧是百分比；
 * 等扫描时加一句扫描结束后继续；管理员暂停了声音分析（响度已做完、只剩声音）时写“已暂停”；全部分析过写“已完成”；有不能分析的曲目时写出首数。分析没有运行时只写“未运行”。
 * 响度不在全库挡时后端只给声音的计数；声音也没开（state=off）时只写“已关闭”。
 * 曲库里还没有曲目时不出现：“已分析 0 首、已完成”没有意义。
 */
export function AnalysisSummary() {
  const m = useMessages(libraryMessages);
  const progress = useAnalysisProgress();
  if (progress.data === undefined) return <PendingStatusRow icon={icon} label={m.audioAnalysis} query={progress} />;
  const data = progress.data;
  if (data.state === "unavailable") return <StatusRow icon={icon} label={m.audioAnalysis} value={m.notRunning} />;
  if (data.state === "off") return <StatusRow icon={icon} label={m.audioAnalysis} value={m.analysisOff} />;
  if (data.total === 0) return null;
  const failed = data.failed > 0 ? m.failedAnalysis(data.failed) : null;
  if (data.analyzed + data.failed >= data.total) {
    return <StatusRow icon={icon} label={m.audioAnalysis} detail={failed ?? m.analyzed(data.analyzed)} value={m.done} />;
  }
  const parts = [m.analyzedOf(data.analyzed, data.total), data.state === "waiting_for_scan" ? m.continueAfterScan : null, failed];
  if (data.state === "paused") {
    return <StatusRow icon={icon} label={m.audioAnalysis} detail={parts.filter((part): part is string => part !== null).join(punct().clause)} value={m.paused} />;
  }
  return (
    <StatusRow
      icon={icon}
      label={m.audioAnalysis}
      detail={parts.filter((part): part is string => part !== null).join(punct().clause)}
      value={`${Math.floor((data.analyzed / data.total) * 100)}%`}
    />
  );
}
