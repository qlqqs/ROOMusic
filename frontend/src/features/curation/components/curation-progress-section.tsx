import { Link } from "@tanstack/react-router";
import { AudioWaveform, ChevronRight, CircleCheck, CircleDashed, CircleQuestionMark, Disc3, FileText, Hash, Image, Puzzle, UserRound } from "lucide-react";
import type { ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Meter, QueryContent, SettingRow, SettingsGroup, Skeleton } from "../../../shared/ui";
import type { CurationProgressDTO, CurationQueueDTO, CurationSettingsDTO } from "../api/decoders";
import { programStateText, queueNames, queueText } from "../curation-text";
import { useCurationClassifications, useCurationProgress } from "../hooks/use-curation";
import { EvidenceProviderRow } from "./evidence-provider-row";
import { IconCount, IconCounts } from "./icon-counts";
import styles from "./curation-sections.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 已处理的比例：没有发行时为 0。 */
export function processedRatio(progress: CurationProgressDTO): number {
  return progress.releases.total === 0 ? 0 : Math.min(1, progress.releases.processed / progress.releases.total);
}

const queueIcons: Record<CurationQueueDTO["id"], ReactNode> = {
  release: <Disc3 size={16} aria-hidden="true" />,
  artwork: <Image size={16} aria-hidden="true" />,
  lyrics: <FileText size={16} aria-hidden="true" />,
  artist_media: <UserRound size={16} aria-hidden="true" />,
  fingerprint: <AudioWaveform size={16} aria-hidden="true" />,
  plugin_release: <Puzzle size={16} aria-hidden="true" />,
};

/**
 * “进度”卡片：后台的状态、已处理与总数（进度条的数值来自服务器）、各类结果的计数、六条队列（整理链 B，含插件识别）、本地分类、
 * 依据库内或网页写入的修改与当前批次；有冲突的数目链到“外部匹配”，放宽匹配与逐张的修正也在那里；拿不准的待定项写在“模型判断”里。
 * 从未打开过时收成一行；后台工作时每 10 秒刷新（见 progressRefetchInterval）。
 */
export function CurationProgressSection({ settings, refresh }: { settings: CurationSettingsDTO | undefined; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const progress = useCurationProgress(settings);
  const neverEnabled = settings !== undefined && !settings.enabled && settings.enabled_at === null;
  return (
    <SettingsGroup title={m.progress}>
      <QueryContent query={progress} loading={<Skeleton label={m.loadingProgress} lines={3} />}>
        {(data) =>
          neverEnabled ? (
            <SettingRow label={m.status} plainLabel>
              <span className={styles.value}>{m.notOpened(data.releases.total)}</span>
            </SettingRow>
          ) : (
            <ProgressRows progress={data} settings={settings} refresh={refresh} />
          )
        }
      </QueryContent>
    </SettingsGroup>
  );
}

/**
 * 状态的说法：刚关掉或暂停时后台还要一会儿才停下，进度仍是“正在整理”；这时按开关写“正在停止”“正在暂停”，不和开关矛盾。
 */
function stateText(progress: CurationProgressDTO, settings: CurationSettingsDTO | undefined): string {
  const m = messagesFor(curationMessages);
  if (progress.state === "running" && settings !== undefined) {
    if (!settings.enabled) return m.stopping;
    if (settings.paused) return m.pausing_;
  }
  return programStateText[progress.state];
}

function ProgressRows({ progress, settings, refresh }: { progress: CurationProgressDTO; settings: CurationSettingsDTO | undefined; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const { releases } = progress;
  const state = stateText(progress, settings);
  const finished = progress.state === "idle" && progress.last_pass_finished_at !== null ? m.lastPassFinished(formatDateTime(progress.last_pass_finished_at)) : "";
  return (
    <>
      <SettingRow label={m.status} plainLabel>
        <span className={styles.value}>
          {state}
          {finished}
        </span>
      </SettingRow>
      <SettingRow label={m.processed} plainLabel>
        <span className={styles.meterValue}>
          <span className={styles.meter}>
            <Meter label={m.processedReleases} value={releases.processed} max={releases.total} />
          </span>
          <span className={styles.value}>
            {formatCount(releases.processed)} / {formatCount(releases.total)}
          </span>
        </span>
      </SettingRow>
      <SettingRow label={m.result} plainLabel>
        <ResultBar releases={releases} />
        <Link to="/settings/library" search={{}} className={styles.countLink} aria-label={m.requeryLocation}>
          <span aria-hidden="true">{m.fullLibrary}</span>
          <ChevronRight size={16} aria-hidden="true" />
        </Link>
      </SettingRow>
      {progress.state === "unavailable" ? null : (
        <div className={styles.queueGrid} role="list" aria-label={m.backgroundQueues} data-settings-flush="">
          {progress.queues.map((queue) => (
            <div key={queue.id} role="listitem" className={styles.queueCell} data-state={queue.state} aria-label={m.queueLabel(queueNames[queue.id], queueText(queue, formatDateTime))}>
              <span className={styles.queueName} aria-hidden="true">
                {queueIcons[queue.id]}
                {queueNames[queue.id]}
              </span>
              <span className={styles.queueState} aria-hidden="true">
                {queueText(queue, formatDateTime)}
              </span>
            </div>
          ))}
        </div>
      )}
      <ClassificationRow />
      <EvidenceProviderRow refresh={refresh} />
      {progress.batch === null ? null : (
        <SettingRow label={m.currentBatch} plainLabel>
          <span className={styles.value}>
            {m.batchStarted(formatDateTime(progress.batch.opened_at), progress.batch.operations)}{" "}
            <Link to="/settings/operations" search={{ batch: progress.batch.id }}>
              {m.viewChanges}
            </Link>
          </span>
        </SettingRow>
      )}
    </>
  );
}

/**
 * 识别结果的堆叠条：已匹配（金色）、未匹配（灰）、有冲突（金色斜纹），宽度按张数；图例写数目，有冲突链到外部匹配。
 * 等待重试与查询出错不在条里，跟在图例后面。
 */
/** 结果条各段的填充：已匹配实心、未匹配中性、有冲突条纹（与图例的圆点相同）。 */
const partPattern = { matched: "solid", unmatched: "muted", conflict: "stripe" } as const;

function ResultBar({ releases }: { releases: CurationProgressDTO["releases"] }) {
  const m = useMessages(curationMessages);
  const parts = [
    { key: "matched", label: m.matched, count: releases.matched },
    { key: "unmatched", label: m.unmatched, count: releases.unmatched },
    { key: "conflict", label: m.conflicted, count: releases.conflict },
  ] as const;
  const sum = parts.reduce((total, part) => total + part.count, 0);
  const summary = parts.map((part) => m.labelCount(part.label, part.count)).join(m.clauseJoin);
  return (
    <span className={styles.result}>
      {sum === 0 ? null : (
        <Meter label={summary} max={sum} parts={parts.map((part) => ({ key: part.key, value: part.count, pattern: partPattern[part.key] }))} />
      )}
      <span className={styles.legend}>
        {parts.map((part) => (
          <span key={part.key} className={styles.legendItem}>
            <span className={styles.dot} data-part={part.key} aria-hidden="true" />
            {part.key === "conflict" && part.count > 0 ? <Link to="/inbox" search={{ category: "source" }}>{m.conflictCount(part.count)}</Link> : m.labelCount(part.label, part.count)}
          </span>
        ))}
        {releases.try_later > 0 ? <span className={styles.legendItem}>{m.tryLater(releases.try_later)}</span> : null}
        {releases.query_error > 0 ? <span className={styles.legendItem}>{m.queryError(releases.query_error)}</span> : null}
      </span>
    </span>
  );
}

/** 本地分类（整理链 A）：可见发行按信息完整程度的四类计数，按查询先后排列，决定排队的先后。读不到时不显示这一行。 */
function ClassificationRow() {
  const m = useMessages(curationMessages);
  const classifications = useCurationClassifications();
  const data = classifications.data;
  if (data === undefined) return null;
  const { releases } = data;
  return (
    <SettingRow label={m.localCategories} description={m.localCategoriesDescription} plainLabel>
      <IconCounts>
        <IconCount icon={<Hash size={16} aria-hidden="true" />} label={m.taggedId} count={releases.tagged_id} />
        <IconCount icon={<CircleDashed size={16} aria-hidden="true" />} label={m.hasGaps} count={releases.has_gaps} />
        <IconCount icon={<CircleCheck size={16} aria-hidden="true" />} label={m.localComplete} count={releases.local_complete} />
        <IconCount icon={<CircleQuestionMark size={16} aria-hidden="true" />} label={m.insufficient} count={releases.insufficient} />
      </IconCounts>
    </SettingRow>
  );
}
