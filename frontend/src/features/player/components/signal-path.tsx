import { ArrowDownToLine, ArrowLeftRight, AudioWaveform, Binary, FileAudio, Grip, type LucideIcon, Merge, MonitorSpeaker, SlidersHorizontal, SlidersVertical, Waves, X, Zap } from "lucide-react";
import { useId, useState } from "react";
import { dsdRateName } from "../../../shared/lib/dsd";
import { AnchoredPopover, Button, StatusTag, useTooltip, VisuallyHidden } from "../../../shared/ui";
import { useTrackAnalysis } from "../hooks/use-track-analysis";
import { usePlayerSelector } from "../player-provider";
import type { Signal, SignalQuality, SignalStep } from "../zones/model";
import { gainLabel, sourceFormat } from "./player-labels";
import styles from "./signal-path.module.css";
import { messagesFor, punct, useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

const qualityLabels: Record<SignalQuality, string> = { get lossless() { return messagesFor(playerMessages).qualityLossless; }, get enhanced() { return messagesFor(playerMessages).qualityEnhanced; }, get high() { return messagesFor(playerMessages).qualityHigh; }, get low() { return messagesFor(playerMessages).qualityLow; } };
const qualityIcons: Record<SignalQuality, LucideIcon> = { lossless: AudioWaveform, enhanced: SlidersHorizontal, high: ArrowLeftRight, low: AudioWaveform };

const codecNames = new Map([
  ["ape", "APE"],
  ["wavpack", "WavPack"],
  ["wavpack_hybrid", "WavPack"],
  ["aiff", "AIFF"],
  ["opus", "Opus"],
  ["vorbis", "Vorbis"],
]);

/** 编码名：表里有的用短名，其他写成大写。 */
function codecName(codec: string): string {
  const lower = codec.toLowerCase();
  if (lower === "dsf" || lower === "dff") return `DSD${punct().paren(lower.toUpperCase())}`;
  return codecNames.get(lower) ?? codec.toUpperCase();
}

function rateLabel(sampleRate: number): string {
  return dsdRateName(sampleRate) ?? `${sampleRate / 1000} kHz`;
}

function formatLabel(codec: string, sampleRate: number, bitDepth: number | null): string {
  const dsd = dsdRateName(sampleRate);
  if (dsd !== null) return `${codecName(codec)} ${dsd}`;
  return `${codecName(codec)} ${rateLabel(sampleRate)}${bitDepth === null ? "" : ` ${bitDepth} bit`}`;
}

const stepIcons: Record<SignalStep["kind"], LucideIcon> = {
  source: FileAudio,
  convert: ArrowLeftRight,
  sample_rate: ArrowLeftRight,
  dsd_to_pcm: Zap,
  downmix: Merge,
  peq: SlidersVertical,
  convolution: Waves,
  leveling: SlidersHorizontal,
  headroom: ArrowDownToLine,
  dither: Grip,
  encode: Binary,
};

/** 链上一步的两行：上面是步骤名，下面是取值。 */
function stepParts(step: SignalStep): { label: string; value: string } {
  const m = messagesFor(playerMessages);
  switch (step.kind) {
    case "source":
      return { label: m.source, value: formatLabel(step.params.codec, step.params.sampleRate, step.params.bitDepth) };
    case "convert":
    case "sample_rate":
      return { label: m.resample, value: `${rateLabel(step.params.fromRate)} → ${rateLabel(step.params.toRate)}` };
    case "dsd_to_pcm":
      return { label: m.dsdToPcm, value: `${step.params.from} → PCM ${rateLabel(step.params.toRate)}` };
    case "downmix":
      return { label: step.params.mode === "select" ? m.channelSelect : m.downmix, value: `${step.params.fromLayout ?? step.params.fromChannels} → ${step.params.toLayout ?? step.params.toChannels}` };
    case "peq":
      return { label: m.peq, value: `${step.params.label} · ${m.bandsCount(step.params.bands)}` };
    case "convolution":
      return { label: m.convolution, value: `${step.params.name} · ${m.taps(step.params.taps)}` };
    case "leveling":
      return { label: m.leveling, value: gainLabel(step.params.gainDb) };
    case "headroom":
      return { label: "Headroom", value: gainLabel(step.params.gainDb) };
    case "dither":
      return { label: m.dither, value: `${step.params.kind.toUpperCase()} ${step.params.bits} bit` };
    case "encode":
      return { label: m.encode, value: step.params.bitrateKbps === null ? formatLabel(step.params.codec, step.params.sampleRate, step.params.bitDepth) : `${codecName(step.params.codec)} ${step.params.bitrateKbps} kbps` };
  }
}

/** 响度数值：一位小数，负号用 −，0 写 0.0。 */
function formatLevel(value: number): string {
  const rounded = Math.round(value * 10) / 10;
  if (rounded === 0) return "0.0";
  return `${rounded < 0 ? "−" : ""}${Math.abs(rounded).toFixed(1)}`;
}

type Measurement = { label: string; value: string };

/** 底部测量格：响度、范围、峰值（当前曲目的分析结果）与处理速度，缺的项不显示。 */
function useMeasurements(signal: Signal): Measurement[] {
  const m = useMessages(playerMessages);
  const trackId = usePlayerSelector((snapshot) => snapshot.current?.track.trackId ?? null);
  const analysis = useTrackAnalysis(trackId);
  const lufs = analysis?.integratedLufs ?? null;
  const range = analysis?.loudnessRangeLu ?? null;
  const peak = analysis?.truePeakDbtp ?? null;
  const cells: (Measurement | null)[] = [
    lufs === null ? null : { label: m.loudness, value: `${formatLevel(lufs)} LUFS` },
    range === null ? null : { label: m.range, value: `${formatLevel(range)} LU` },
    peak === null ? null : { label: m.peak, value: `${formatLevel(peak)} dBTP` },
    signal.processingSpeed === null ? null : { label: m.processingSpeed, value: `${signal.processingSpeed.toFixed(1)}×` },
  ];
  return cells.filter((cell) => cell !== null);
}

/** 入口的读屏名与悬停提示：格式在前，质量与削波在后（如“信号路径：FLAC 24/96，无损”），不只靠圆点颜色。 */
function entryLabel(format: string, signal: Signal): string {
  const m = messagesFor(playerMessages);
  return m.signalPathSummary(format, qualityLabels[signal.quality], signal.clipping === true);
}

/** 正在控制的播放区里正在放的那首的信号路径。 */
function useSignal(): Signal | null {
  return usePlayerSelector((snapshot) => snapshot.zone?.signal ?? null);
}

/**
 * 信号路径入口：放在传输键最左边一格（与图标按钮同宽），只有一个质量色的呼吸圆点，没有可见文字；格式、质量与削波写在读屏名和悬停提示里。
 * 播放中圆点约 4 秒一次呼吸，暂停、缓冲、出错时静止；削波时变警示色并快速脉动（动画只在 CSS 里，减少动态效果时没有）。
 * 没有信号路径时格子仍在（传输键不随曲目左右移动），但不是按钮，格式只留给读屏；没有当前曲目时格子是空的。
 */
export function SignalPathButton() {
  const signal = useSignal();
  const track = usePlayerSelector((snapshot) => snapshot.current?.track ?? null);
  const breathing = usePlayerSelector((snapshot) => snapshot.status === "playing" && snapshot.fault === null);
  const [anchor, setAnchor] = useState<DOMRect | null>(null);
  const format = track === null ? "" : sourceFormat(track);
  const label = signal === null ? undefined : entryLabel(format, signal);
  const tip = useTooltip(label);
  if (signal === null || track === null) {
    if (anchor !== null) setAnchor(null);
    return <span className={styles.slot}>{track === null ? null : <VisuallyHidden>{format}</VisuallyHidden>}</span>;
  }
  const clipping = signal.clipping === true;
  return <span className={styles.slot}>
    <button type="button" className={styles.trigger} data-quality={signal.quality} data-clipping={clipping ? "" : undefined} data-state={breathing ? "breathing" : undefined} aria-label={label} {...tip.triggerProps} onClick={(event) => setAnchor(event.currentTarget.getBoundingClientRect())}>
      <span className={styles.dot} aria-hidden="true" />
    </button>
    {tip.tooltip}
    <SignalPathDialog signal={signal} anchor={anchor} onClose={() => setAnchor(null)} />
  </span>;
}

/** 决定整体质量的那一步：链上第一个与整体评级相同的步骤；整体是无损时没有哪一步拉低质量，不标。 */
function worstIndex(signal: Signal): number {
  if (signal.quality === "lossless") return -1;
  return signal.steps.findIndex((step) => step.quality === signal.quality);
}

/**
 * 信号路径弹层（340px）：头部是质量词与“来源格式 → 输出设备”，削波时下面一条“正在削波”；中间是从来源到输出设备的竖向链，
 * 每步“步骤名 + 取值”，最差一步加粗；底部是测量格。桌面在圆点上方（圆点在视口上半部时改在下方），窄屏从底部弹出。
 */
function SignalPathDialog({ signal, anchor, onClose }: { signal: Signal; anchor: DOMRect | null; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const titleId = useId();
  const deviceName = usePlayerSelector((snapshot) => snapshot.device?.name ?? null);
  const measurements = useMeasurements(signal);
  const source = signal.steps.find((step) => step.kind === "source");
  const sourceText = source === undefined ? null : stepParts(source).value;
  const subtitle = [sourceText, deviceName].filter((part) => part !== null).join(" → ");
  const worst = worstIndex(signal);
  const QualityIcon = qualityIcons[signal.quality];
  return <AnchoredPopover anchor={anchor} titleId={titleId} onClose={onClose} width={340}>
    <div className={styles.content} data-quality={signal.quality}>
      <div className={styles.header}>
        <span className={styles.badge} aria-hidden="true"><QualityIcon size={20} /></span>
        <div className={styles.heading}>
          <h2 id={titleId} className={styles.title}><VisuallyHidden>{m.signalPathPrefix}</VisuallyHidden>{qualityLabels[signal.quality]}{signal.clipping === true ? <VisuallyHidden>{m.clippingSuffix}</VisuallyHidden> : null}</h2>
          {subtitle === "" ? null : <p className={styles.subtitle}>{subtitle}</p>}
        </div>
        <Button variant="icon" icon={<X size={16} />} label={m.close} onClick={onClose} />
      </div>
      {signal.clipping === true ? <p className={styles.clipping}>{m.clipping}</p> : null}
      <ol role="list" className={styles.chain}>
        {signal.steps.map((step, index) => {
          const Icon = stepIcons[step.kind];
          const { label, value } = stepParts(step);
          return <li key={`${index}-${step.kind}`} data-worst={index === worst ? "" : undefined}>
            <span className={styles.node} data-quality={step.quality} aria-hidden="true"><Icon size={12} /></span>
            <span className={styles.step}>
              <span className={styles.label}>{label}</span>
              <span className={styles.value}>{value}{step.lossy ? <StatusTag>{m.lossy}</StatusTag> : null}{step.compat ? <StatusTag>{m.compatConversion}</StatusTag> : null}</span>
            </span>
          </li>;
        })}
        {deviceName === null ? null : <li>
          <span className={`${styles.node} ${styles.output}`} data-quality={signal.quality} aria-hidden="true"><MonitorSpeaker size={12} /></span>
          <span className={styles.step}><span className={styles.label}>{m.output}</span><span className={styles.value}>{deviceName}</span></span>
        </li>}
      </ol>
      {measurements.length === 0 ? null : <dl className={styles.measurements}>
        {measurements.map(({ label, value }) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
      </dl>}
    </div>
  </AnchoredPopover>;
}
