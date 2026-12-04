import { Link } from "@tanstack/react-router";
import { CircleAlert, ImagePlus, ScanSearch } from "lucide-react";
import { FlowStep, type FlowStepLinkProps } from "../../../shared/ui";
import type { CurationSettingsDTO } from "../api/decoders";
import { programStateText, queueNames } from "../curation-text";
import { useCurationProgress } from "../hooks/use-curation";
import { useRelaxedMatchCounts } from "../hooks/use-relaxed-matches";
import { redoFlow } from "../redo-flow";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

const toCuration = (props: FlowStepLinkProps) => <Link to="/settings/library" search={{ tab: "curation" }} {...props} />;
const toMatches = (props: FlowStepLinkProps) => <Link to="/inbox" search={{ category: "source" }} {...props} />;

/**
 * 曲库流程条的后三步（自动整理）：识别（对上外部资料的张数 / 总数）、补全（封面、歌词、艺人资料与声纹四条队列，在跑的与还有剩余却在等的列出来）、
 * 等你决定（有冲突与放宽匹配的张数，链到外部匹配；有冲突时是金色）。没有打开自动整理时前两步写“未打开”。
 * 全库重扫在修正、查询或判断时，“识别”一步转圈并在已匹配数下面加一行重扫进度（备份、撤销与扫描时落在“扫描”一步，由曲库页传过去）。
 */
export function CurationFlowSteps({ settings }: { settings: CurationSettingsDTO | undefined }) {
  const m = useMessages(curationMessages);
  const progress = useCurationProgress(settings);
  const relaxed = useRelaxedMatchCounts();
  const data = progress.data;
  const off = data !== undefined && data.state === "disabled";
  const matched = data === undefined ? null : off ? programStateText.disabled : m.matchedOf(data.releases.matched, data.releases.total);
  const flow = redoFlow(data?.redo_run);
  const redo = flow?.node === "identify" ? flow : null;
  const enrichQueues = data?.queues.filter((queue) => queue.id !== "release") ?? [];
  const running = enrichQueues.filter((queue) => queue.state === "running").map((queue) => queueNames[queue.id]);
  // 还有剩余却停着的队列（限流、来源不可用、暂停）：写出是哪几条在等，不说“都已完成”。
  const waiting = enrichQueues.filter((queue) => queue.state !== "running" && queue.remaining > 0).map((queue) => (queue.pause_reason === "rate_limited" ? m.queueRateLimited(queueNames[queue.id]) : m.queueWaiting(queueNames[queue.id])));
  const enrich =
    data === undefined
      ? null
      : off
        ? programStateText.disabled
        : [running.length > 0 ? m.filling(running.join(m.listJoin)) : "", ...waiting].filter((part) => part !== "").join(m.clauseJoin) || (data.state === "paused" ? programStateText.paused : m.allDone);
  const conflicts = data?.releases.conflict;
  const relaxedCount = relaxed.data?.all;
  const decideText = conflicts === undefined ? null : `${m.conflictsCount(conflicts)}${relaxedCount === undefined ? "" : `${m.clauseJoin}${m.relaxedCount(relaxedCount)}`}`;
  return (
    <>
      <FlowStep
        icon={<ScanSearch size={16} />}
        name={m.identify}
        value={
          redo === null ? (
            matched
          ) : (
            <>
              <span>{matched}</span>
              <span>{redo.brief}</span>
            </>
          )
        }
        valueText={redo === null ? (matched ?? m.loadingShort) : `${matched ?? m.loadingShort}${m.clauseJoin}${redo.text}`}
        tone={redo !== null || data?.queues.some((queue) => queue.id === "release" && queue.state === "running") ? "active" : "default"}
        renderLink={toCuration}
      />
      <FlowStep icon={<ImagePlus size={16} />} name={m.enrich} value={enrich} valueText={enrich ?? m.loadingShort} tone={running.length > 0 ? "active" : "default"} renderLink={toCuration} />
      <FlowStep
        icon={<CircleAlert size={16} />}
        name={m.yourDecision}
        value={
          conflicts === undefined ? null : (
            <>
              <span>{m.conflictsCount(conflicts)}</span>
              {relaxedCount === undefined ? null : <span>{m.relaxedCount(relaxedCount)}</span>}
            </>
          )
        }
        valueText={decideText ?? m.loadingShort}
        tone={conflicts !== undefined && conflicts > 0 ? "attention" : "default"}
        renderLink={toMatches}
      />
    </>
  );
}
