import { Link } from "@tanstack/react-router";
import { CircleAlert, ImagePlus, ScanSearch } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { FlowStep, type FlowStepLinkProps } from "../../../shared/ui";
import type { CurationSettingsDTO } from "../api/decoders";
import { programStateText, queueNames } from "../curation-text";
import { useCurationProgress } from "../hooks/use-curation";
import { useRelaxedMatchCounts } from "../hooks/use-relaxed-matches";

const toCuration = (props: FlowStepLinkProps) => <Link to="/settings/library" search={{ tab: "curation" }} {...props} />;
const toMatches = (props: FlowStepLinkProps) => <Link to="/matches" {...props} />;

/**
 * 曲库流程条的后三步（自动整理）：识别（对上外部资料的张数 / 总数）、补全（封面、歌词、艺人资料与声纹四条队列，在跑的与还有剩余却在等的列出来）、
 * 等你决定（有冲突与放宽匹配的张数，链到外部匹配；有冲突时是金色）。没有打开自动整理时前两步写“未打开”。
 */
export function CurationFlowSteps({ settings }: { settings: CurationSettingsDTO | undefined }) {
  const progress = useCurationProgress(settings);
  const relaxed = useRelaxedMatchCounts();
  const data = progress.data;
  const off = data !== undefined && data.state === "disabled";
  const matched = data === undefined ? null : off ? programStateText.disabled : `${formatCount(data.releases.matched)} / ${formatCount(data.releases.total)} 已匹配`;
  const enrichQueues = data?.queues.filter((queue) => queue.id !== "release") ?? [];
  const running = enrichQueues.filter((queue) => queue.state === "running").map((queue) => queueNames[queue.id]);
  // 还有剩余却停着的队列（限流、来源不可用、暂停）：写出是哪几条在等，不说“都已完成”。
  const waiting = enrichQueues.filter((queue) => queue.state !== "running" && queue.remaining > 0).map((queue) => `${queueNames[queue.id]}${queue.pause_reason === "rate_limited" ? "限流" : "等待中"}`);
  const enrich =
    data === undefined
      ? null
      : off
        ? programStateText.disabled
        : [running.length > 0 ? `正在补全${running.join("、")}` : "", ...waiting].filter((part) => part !== "").join("，") || (data.state === "paused" ? programStateText.paused : "全部完成");
  const conflicts = data?.releases.conflict;
  const relaxedCount = relaxed.data?.all;
  const decideText = conflicts === undefined ? null : `${formatCount(conflicts)} 张有冲突${relaxedCount === undefined ? "" : `，${formatCount(relaxedCount)} 张放宽匹配`}`;
  return (
    <>
      <FlowStep icon={<ScanSearch size={16} />} name="识别" value={matched} valueText={matched ?? "加载中"} tone={data?.queues.some((queue) => queue.id === "release" && queue.state === "running") ? "active" : "default"} renderLink={toCuration} />
      <FlowStep icon={<ImagePlus size={16} />} name="补全" value={enrich} valueText={enrich ?? "加载中"} tone={running.length > 0 ? "active" : "default"} renderLink={toCuration} />
      <FlowStep
        icon={<CircleAlert size={16} />}
        name="待你决定"
        value={
          conflicts === undefined ? null : (
            <>
              {formatCount(conflicts)} 张有冲突
              {relaxedCount === undefined ? null : (
                <>
                  <br />
                  {formatCount(relaxedCount)} 张放宽匹配
                </>
              )}
            </>
          )
        }
        valueText={decideText ?? "加载中"}
        tone={conflicts !== undefined && conflicts > 0 ? "attention" : "default"}
        renderLink={toMatches}
      />
    </>
  );
}
