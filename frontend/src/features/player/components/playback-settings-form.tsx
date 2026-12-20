import { FolderCog } from "lucide-react";
import { useRef, useState } from "react";
import {
  crossfadeDurations,
  customSampleRates,
  levelingModes,
  sampleRateFilters,
  sampleRateStrategies,
  streamQualities,
  type CrossfadeSeconds,
  type LevelingMode,
  type SampleRateFilter,
  type SampleRateStrategy,
  type StreamQuality,
} from "../zones/model";
import { IrFilesDialog } from "../convolution/ir-files-dialog";
import { useIrFiles } from "../convolution/hooks";
import { sourceLabel } from "../peq/document";
import { PeqEditorDialog } from "../peq/peq-editor";
import { SettingsTargetProvider, useSettingsTarget } from "./settings-target";
import { Button, Segmented, SettingRow, SettingsGroup, Switch, VisuallyHidden } from "../../../shared/ui";
import { gainLabel } from "./player-labels";
import styles from "./playback-settings-form.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

const levelingLabels: Record<LevelingMode, string> = { get off() { return messagesFor(playerMessages).levelingOff; }, get auto() { return messagesFor(playerMessages).levelingAuto; }, get track() { return messagesFor(playerMessages).levelingTrack; }, get album() { return messagesFor(playerMessages).levelingAlbum; } };
const qualityLabels: Record<StreamQuality, string> = { get lossless() { return messagesFor(playerMessages).streamLossless; }, get lossy() { return messagesFor(playerMessages).streamLossy; } };
const strategyLabels: Record<SampleRateStrategy, string> = { get none() { return messagesFor(playerMessages).strategyNone; }, get max_sample_rate() { return messagesFor(playerMessages).strategyMaxSampleRate; }, get power_of_2() { return messagesFor(playerMessages).strategyPowerOf2; }, get custom() { return messagesFor(playerMessages).strategyCustom; } };
const filterLabels: Record<SampleRateFilter, string> = {
  get linear_precise() { return messagesFor(playerMessages).filterLinearPrecise; },
  get minimum_precise() { return messagesFor(playerMessages).filterMinimumPrecise; },
  get linear_smooth() { return messagesFor(playerMessages).filterLinearSmooth; },
  get minimum_smooth() { return messagesFor(playerMessages).filterMinimumSmooth; },
};
/** 选“指定采样率”时还没选过具体值，先用 96 kHz。 */
const DEFAULT_CUSTOM_RATE = 96000;

type Option<T extends string | number> = { value: T; label: string };

/** 下拉选择：选中即提交。名称来自所在设置行的 label（id 由行给出）。 */
function Select<T extends string | number>({ id, describedBy, options, value, disabled, onChange }: { id: string; describedBy?: string | undefined; options: readonly Option<T>[]; value: T; disabled: boolean; onChange: (value: T) => void }) {
  return (
    <select id={id} aria-describedby={describedBy} value={value} disabled={disabled} onChange={(event) => {
      const picked = options.find((option) => String(option.value) === event.target.value);
      if (picked !== undefined) onChange(picked.value);
    }}>
      {options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
    </select>
  );
}

/** Headroom 增益滑块：拖动时只改本地显示，松手、按键抬起或离开时才发出，同一个草稿值只发一次；服务端的值变了就跟上服务端。 */
function GainSlider({ id, value, disabled, onCommit }: { id: string; value: number; disabled: boolean; onCommit: (db: number) => void }) {
  // 每次拖动换一个草稿对象；发出过的草稿记在 ref 里（松手与失焦可能在同一批事件里，等不到重新渲染）。
  const [draft, setDraft] = useState<{ db: number } | null>(null);
  const sent = useRef<{ db: number } | null>(null);
  const [seen, setSeen] = useState(value);
  if (value !== seen) {
    setSeen(value);
    setDraft(null);
  }
  const shown = draft?.db ?? value;
  const commit = () => {
    if (draft === null || draft === sent.current || draft.db === value) return;
    sent.current = draft;
    onCommit(draft.db);
  };
  return (
    <div className={styles.slider}>
      <input id={id} type="range" min={-30} max={0} step={0.1} value={shown} aria-valuetext={gainLabel(shown)} disabled={disabled} onChange={(event) => setDraft({ db: Math.round(Number(event.target.value) * 10) / 10 })} onPointerUp={commit} onKeyUp={commit} onBlur={commit} />
      <output htmlFor={id} className={styles.sliderValue}>{gainLabel(shown)}</output>
    </div>
  );
}

/** 均衡曲线的一句话：套用的配置名与段数；还没有频段时说明。 */
function peqSummary(name: string | null, bands: number): string {
  const m = messagesFor(playerMessages);
  if (bands === 0) return m.noBands;
  return m.bandsSummary(name, bands);
}

/** 参数均衡：开关在行尾；打开后下面多一行“均衡曲线”，“编辑…”打开编辑面板。 */
function PeqRows({ disabled }: { disabled: boolean }) {
  const m = useMessages(playerMessages);
  const target = useSettingsTarget();
  const peq = target.settings.peq;
  const [editing, setEditing] = useState(false);
  return (
    <>
      <SettingRow label={m.peq}>
        {(ids) => <Switch id={ids.controlId} checked={peq.enabled} disabled={disabled} onChange={(enabled) => target.set({ peq: { ...peq, enabled } })} />}
      </SettingRow>
      {peq.enabled ? (
        <SettingRow label={m.eqCurve} description={peqSummary(sourceLabel(peq.source), peq.bands.length)} nested plainLabel>
          <Button disabled={disabled} onClick={() => setEditing(true)}><span>{m.edit}<VisuallyHidden>{m.peq}</VisuallyHidden>…</span></Button>
        </SettingRow>
      ) : null}
      <PeqEditorDialog open={editing} onClose={() => setEditing(false)} />
    </>
  );
}

/** 卷积：开关在行尾；打开后下面多一行“IR 文件”，选 IR 与“管理 IR 文件”。 */
function ConvolutionRows({ disabled }: { disabled: boolean }) {
  const m = useMessages(playerMessages);
  const target = useSettingsTarget();
  const convolution = target.settings.convolution;
  const files = useIrFiles();
  const [managing, setManaging] = useState(false);
  return (
    <>
      <SettingRow label={m.convolution}>
        {(ids) => <Switch id={ids.controlId} checked={convolution.enabled} disabled={disabled} onChange={(enabled) => target.set({ convolution: { ...convolution, enabled } })} />}
      </SettingRow>
      {convolution.enabled ? (
        <SettingRow label={m.irFile} nested>
          {(ids) => <>
            <select id={ids.controlId} value={convolution.irId ?? ""} disabled={disabled || files.data === undefined} onChange={(event) => {
              if (event.target.value !== "") target.set({ convolution: { ...convolution, irId: event.target.value } });
            }}>
              {convolution.irId === null ? <option value="">{m.chooseIr}</option> : null}
              {files.data?.map((file) => <option key={file.irId} value={file.irId}>{file.name}</option>)}
            </select>
            <Button variant="icon" icon={<FolderCog size={18} />} label={m.manageIr} disabled={disabled} onClick={() => setManaging(true)} />
          </>}
        </SettingRow>
      ) : null}
      <IrFilesDialog open={managing} onClose={() => setManaging(false)} />
    </>
  );
}

/** 参数均衡与卷积都开着时的先后：两步排成一条链，“对调”交换先后。 */
function DspOrder({ disabled }: { disabled: boolean }) {
  const m = useMessages(playerMessages);
  const target = useSettingsTarget();
  const convolution = target.settings.convolution;
  const peqEnabled = target.settings.peq.enabled;
  if (!peqEnabled || !convolution.enabled || convolution.irId === null) return null;
  const order = convolution.beforePeq ? [m.convolution, m.peq] : [m.peq, m.convolution];
  return (
    <SettingRow label={m.processingOrder} plainLabel>
      {(ids) => <>
        <ol role="list" className={styles.chain} aria-labelledby={ids.labelId}>
          {order.map((step) => <li key={step}><span className={styles.node} data-tone="neutral">{step}</span></li>)}
        </ol>
        <Button disabled={disabled} onClick={() => target.set({ convolution: { ...convolution, beforePeq: !convolution.beforePeq } })}><span>{m.swap}<VisuallyHidden>{m.processingOrder}</VisuallyHidden></span></Button>
      </>}
    </SettingRow>
  );
}

/**
 * 设置 › 播放：分“播放”“输出”“音效处理”三组，作用于正在控制的播放区（服务端渲染）；还没读到播放区时禁用。
 * 开关一律在行右端；从属项（渐变时长、目标采样率、均衡曲线、IR 文件、增益）缩进在所属开关或选项下，所属项关着时整行不出现。
 */
export function PlaybackSettingsForm({ zoneId = null }: { zoneId?: string | null }) {
  return (
    <SettingsTargetProvider zoneId={zoneId}>
      <SettingsFormBody />
    </SettingsTargetProvider>
  );
}

function SettingsFormBody() {
  const m = useMessages(playerMessages);
  const target = useSettingsTarget();
  const { settings, disabled } = target;
  return (
    <div className={styles.form}>
      <SettingsGroup title={m.playback}>
        <SettingRow label={m.streamQuality} description={m.streamQualityDescription}>
          {(ids) => <Segmented<StreamQuality>
            {...ids}
            options={streamQualities.map((quality) => ({ value: quality, label: qualityLabels[quality] }))}
            value={settings.quality}
            disabled={disabled}
            onChange={(quality) => target.set({ quality })}
          />}
        </SettingRow>
        {/* 无缝与渐变发生在播放端，第三方客户端自己负责。 */}
        {target.client ? null : (
          <>
            <SettingRow label={m.gapless} description={m.gaplessDescription}>
              {(ids) => <Switch id={ids.controlId} aria-describedby={ids.descriptionId} checked={settings.gapless} disabled={disabled} onChange={(gapless) => target.set({ gapless })} />}
            </SettingRow>
            <SettingRow label={m.crossfade} description={m.crossfadeDescription}>
              {(ids) => <Switch id={ids.controlId} aria-describedby={ids.descriptionId} checked={settings.crossfade} disabled={disabled} onChange={(crossfade) => target.set({ crossfade })} />}
            </SettingRow>
            {settings.crossfade ? (
              <SettingRow label={m.crossfadeDuration} nested>
                {(ids) => <Segmented<CrossfadeSeconds>
                  {...ids}
                  options={crossfadeDurations.map((seconds) => ({ value: seconds, label: m.seconds(seconds) }))}
                  value={settings.crossfadeSeconds}
                  disabled={disabled}
                  onChange={(crossfadeSeconds) => target.set({ crossfadeSeconds })}
                />}
              </SettingRow>
            ) : null}
          </>
        )}
        <SettingRow label={m.volumeLeveling}>
          {(ids) => <Segmented<LevelingMode>
            {...ids}
            options={levelingModes.map((mode) => ({ value: mode, label: levelingLabels[mode] }))}
            value={settings.leveling}
            disabled={disabled}
            onChange={(leveling) => target.set({ leveling })}
          />}
        </SettingRow>
      </SettingsGroup>
      <SettingsGroup title={m.output_}>
        <SettingRow label={m.resample}>
          {(ids) => <Select<SampleRateStrategy>
            id={ids.controlId}
            options={sampleRateStrategies.map((strategy) => ({ value: strategy, label: strategyLabels[strategy] }))}
            value={settings.sampleRate.strategy}
            disabled={disabled}
            onChange={(strategy) => target.set({ sampleRate: { ...settings.sampleRate, strategy, customRate: strategy === "custom" ? (settings.sampleRate.customRate ?? DEFAULT_CUSTOM_RATE) : settings.sampleRate.customRate } })}
          />}
        </SettingRow>
        {settings.sampleRate.strategy === "custom" ? (
          <SettingRow label={m.targetRate} nested>
            {(ids) => <Select<number>
              id={ids.controlId}
              options={customSampleRates.map((rate) => ({ value: rate, label: `${rate / 1000} kHz` }))}
              value={settings.sampleRate.customRate ?? DEFAULT_CUSTOM_RATE}
              disabled={disabled}
              onChange={(customRate) => target.set({ sampleRate: { ...settings.sampleRate, customRate } })}
            />}
          </SettingRow>
        ) : null}
        <SettingRow label={m.resampleFilter}>
          {(ids) => <Select<SampleRateFilter>
            id={ids.controlId}
            options={sampleRateFilters.map((filter) => ({ value: filter, label: filterLabels[filter] }))}
            value={settings.sampleRate.filter}
            disabled={disabled}
            onChange={(filter) => target.set({ sampleRate: { ...settings.sampleRate, filter } })}
          />}
        </SettingRow>
        <SettingRow label={m.downmixToStereo}>
          {(ids) => <Switch id={ids.controlId} checked={settings.downmix.enabled} disabled={disabled} onChange={(enabled) => target.set({ downmix: { enabled } })} />}
        </SettingRow>
      </SettingsGroup>
      <SettingsGroup title={m.effects}>
        <PeqRows disabled={disabled} />
        <ConvolutionRows disabled={disabled} />
        <DspOrder disabled={disabled} />
        <SettingRow label={m.headroom} description={m.headroomDescription}>
          {(ids) => <Switch id={ids.controlId} aria-describedby={ids.descriptionId} checked={settings.headroom.enabled} disabled={disabled} onChange={(enabled) => target.set({ headroom: { ...settings.headroom, enabled } })} />}
        </SettingRow>
        {settings.headroom.enabled ? (
          <SettingRow label={m.gain} nested>
            {(ids) => <GainSlider id={ids.controlId} value={settings.headroom.db} disabled={disabled} onCommit={(db) => target.set({ headroom: { ...settings.headroom, db } })} />}
          </SettingRow>
        ) : null}
        {/* 削波检测不依赖 Headroom（服务端只看这个开关），所以不是 Headroom 的从属项：Headroom 关着时也能开关它。 */}
        <SettingRow label={m.clipIndicator} description={m.clipIndicatorDescription}>
          {(ids) => <Switch id={ids.controlId} aria-describedby={ids.descriptionId} checked={settings.headroom.clipIndicator} disabled={disabled} onChange={(clipIndicator) => target.set({ headroom: { ...settings.headroom, clipIndicator } })} />}
        </SettingRow>
      </SettingsGroup>
    </div>
  );
}
