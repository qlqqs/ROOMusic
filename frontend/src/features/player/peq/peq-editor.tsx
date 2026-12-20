import { BookmarkCheck, ClipboardPaste, Headphones, Plus, Trash2 } from "lucide-react";
import { useId, useRef, useState } from "react";
import { Button, DialogBody, DialogHeader, ModalDialog } from "../../../shared/ui";
import { safeUrl } from "../../../shared/ui/media-text";
import { useSettingsTarget } from "../components/settings-target";
import { bandHasGain, bandHasSlope, newBand, PEQ_MAX_BANDS, type PeqBand, type PeqBandType, peqBandTypes, type PeqChannels, type PeqDocument, peqLimits, peqSlopes, samePeq, sourceLabel, withType } from "./document";
import { usePeqResponse } from "./hooks";
import { OpraDialog } from "./opra-dialog";
import { PeqCurve } from "./peq-curve";
import { PeqImportDialog } from "./peq-import-dialog";
import { PeqPresetsDialog } from "./peq-presets-dialog";
import styles from "./peq.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

const typeLabels: Record<PeqBandType, string> = {
  get peaking() { return messagesFor(playerMessages).bandPeaking; },
  get low_shelf() { return messagesFor(playerMessages).bandLowShelf; },
  get high_shelf() { return messagesFor(playerMessages).bandHighShelf; },
  get low_pass() { return messagesFor(playerMessages).bandLowPass; },
  get high_pass() { return messagesFor(playerMessages).bandHighPass; },
  get band_pass() { return messagesFor(playerMessages).bandBandPass; },
  get notch() { return messagesFor(playerMessages).bandNotch; },
  get all_pass() { return messagesFor(playerMessages).bandAllPass; },
};

type Range = { min: number; max: number };

/** 数字输入：输入时只预览，回车或离开时才提交；输入不成数字时恢复原值。 */
function NumberInput({ label, value, range, step, unit, onPreview, onCommit }: { label: string; value: number; range: Range; step: number; unit: string; onPreview: (value: number) => void; onCommit: (value: number) => void }) {
  const [text, setText] = useState(String(value));
  const [seen, setSeen] = useState(value);
  // 回车后紧接失焦是同一次确认：服务端值还没回来时，同一个数不再提交第二次。
  const committed = useRef<{ base: number; number: number } | null>(null);
  if (value !== seen) {
    setSeen(value);
    setText(String(value));
  }
  const parsed = (raw: string) => {
    const number = Number(raw);
    return raw.trim() === "" || !Number.isFinite(number) ? null : Math.min(range.max, Math.max(range.min, number));
  };
  const commit = () => {
    const number = parsed(text);
    if (number === null) {
      setText(String(value));
      return;
    }
    setText(String(number));
    if (committed.current?.base === value && committed.current.number === number) return;
    committed.current = { base: value, number };
    onCommit(number);
  };
  return (
    <span className={styles.number}>
      <input
        className={styles.numberInput}
        type="number"
        inputMode="decimal"
        aria-label={label}
        value={text}
        min={range.min}
        max={range.max}
        step={step}
        onChange={(event) => {
          setText(event.target.value);
          const number = parsed(event.target.value);
          if (number !== null) onPreview(number);
        }}
        onBlur={commit}
        onKeyDown={(event) => {
          if (event.key === "Enter") commit();
        }}
      />
      <span className={styles.unit} aria-hidden="true">{unit}</span>
    </span>
  );
}

function channelsKey(channels: PeqChannels): string {
  return channels === "all" ? "all" : channels.join(",");
}

function channelOptions(current: PeqChannels): { key: string; label: string; channels: PeqChannels }[] {
  const m = messagesFor(playerMessages);
  const options: { key: string; label: string; channels: PeqChannels }[] = [
    { key: "all", label: m.all, channels: "all" },
    { key: "0", label: m.left, channels: [0] },
    { key: "1", label: m.right, channels: [1] },
  ];
  if (!options.some((option) => option.key === channelsKey(current)) && current !== "all") options.push({ key: channelsKey(current), label: current.map((channel) => m.channelN(channel + 1)).join(m.channelJoin), channels: current });
  return options;
}

type Change = (next: PeqDocument, commit: boolean) => void;

function BandRow({ band, index, draft, onChange }: { band: PeqBand; index: number; draft: PeqDocument; onChange: Change }) {
  const m = useMessages(playerMessages);
  const name = m.bandN(index + 1);
  const update = (patch: Partial<PeqBand>, commit: boolean) => onChange({ ...draft, bands: draft.bands.map((item, at) => (at === index ? { ...item, ...patch } : item)) }, commit);
  const options = channelOptions(band.channels);
  return (
    <li className={styles.band} data-off={band.enabled ? undefined : ""}>
      <input type="checkbox" className={styles.check} aria-label={m.enableBand(name)} checked={band.enabled} onChange={(event) => update({ enabled: event.target.checked }, true)} />
      <select aria-label={m.bandType(name)} value={band.type} onChange={(event) => onChange({ ...draft, bands: draft.bands.map((item, at) => (at === index ? withType(item, event.target.value as PeqBandType) : item)) }, true)}>
        {peqBandTypes.map((type) => <option key={type} value={type}>{typeLabels[type]}</option>)}
      </select>
      <NumberInput label={m.bandFrequency(name)} value={band.freqHz} range={peqLimits.freqHz} step={1} unit="Hz" onPreview={(freqHz) => update({ freqHz }, false)} onCommit={(freqHz) => update({ freqHz }, true)} />
      {bandHasGain(band.type) ? (
        <NumberInput label={m.bandGain(name)} value={band.gainDb ?? 0} range={peqLimits.gainDb} step={0.1} unit="dB" onPreview={(gainDb) => update({ gainDb }, false)} onCommit={(gainDb) => update({ gainDb }, true)} />
      ) : <span className={styles.empty} />}
      {bandHasSlope(band.type) ? (
        <select aria-label={m.bandSlope(name)} value={band.slopeDb ?? 12} onChange={(event) => update({ slopeDb: Number(event.target.value) }, true)}>
          {peqSlopes.map((slope) => <option key={slope} value={slope}>{slope} dB/oct</option>)}
        </select>
      ) : (
        <NumberInput label={`${name} Q`} value={band.q ?? 0.71} range={peqLimits.q} step={0.01} unit="Q" onPreview={(q) => update({ q }, false)} onCommit={(q) => update({ q }, true)} />
      )}
      <select aria-label={m.bandChannels(name)} value={channelsKey(band.channels)} onChange={(event) => update({ channels: options.find((option) => option.key === event.target.value)?.channels ?? "all" }, true)}>
        {options.map((option) => <option key={option.key} value={option.key}>{option.label}</option>)}
      </select>
      <Button variant="icon" icon={<Trash2 size={16} />} label={m.deleteBand(name)} onClick={() => onChange({ ...draft, bands: draft.bands.filter((_, at) => at !== index) }, true)} />
    </li>
  );
}

/** PEQ 编辑面板：改动先进本地草稿并预览曲线，一次完成的操作提交一次完整文档。 */
function PeqEditorBody({ titleId, onClose }: { titleId: string; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const target = useSettingsTarget();
  const server = target.settings.peq;
  const [draft, setDraft] = useState(server);
  const [seen, setSeen] = useState(server);
  if (!samePeq(server, seen)) {
    setSeen(server);
    setDraft(server);
  }
  const [panel, setPanel] = useState<"opra" | "import" | "presets" | null>(null);
  const response = usePeqResponse(draft);
  const change: Change = (next, commit) => {
    setDraft(next);
    if (commit && !samePeq(next, server)) target.set({ peq: next });
  };
  const apply = (peq: PeqDocument) => {
    change({ ...peq, enabled: true }, true);
    setPanel(null);
  };
  const label = sourceLabel(draft.source);
  const opraLink = draft.source?.kind === "opra" ? safeUrl(draft.source.link) : null;
  return (
    <>
      <DialogHeader
        titleId={titleId}
        title={m.peq}
        description={
          label === null ? undefined : draft.source?.kind === "opra" && opraLink !== null ? (
            <>
              {draft.source.product} · <a href={opraLink} target="_blank" rel="noreferrer">{draft.source.author}</a>
            </>
          ) : (
            label
          )
        }
        actions={
          <>
            <Button variant="icon" icon={<Headphones size={18} />} label={m.headphoneCorrection} onClick={() => setPanel("opra")} />
            <Button variant="icon" icon={<ClipboardPaste size={18} />} label={m.pasteImport} onClick={() => setPanel("import")} />
            <Button variant="icon" icon={<BookmarkCheck size={18} />} label={m.presets} onClick={() => setPanel("presets")} />
          </>
        }
        onClose={onClose}
      />
      <DialogBody>
      <div className={styles.editor}>
      <label className={styles.preamp}>
        <span className={styles.label}>{m.preamp}</span>
        <NumberInput label={m.preamp} value={draft.preampDb} range={peqLimits.preampDb} step={0.1} unit="dB" onPreview={(preampDb) => change({ ...draft, preampDb }, false)} onCommit={(preampDb) => change({ ...draft, preampDb }, true)} />
      </label>
      <PeqCurve curves={response.data ?? []} />
      <ol className={styles.bands}>
        {draft.bands.map((band, index) => <BandRow key={index} band={band} index={index} draft={draft} onChange={change} />)}
      </ol>
      <div>
        <Button variant="icon" icon={<Plus size={18} />} label={m.addBand} disabled={draft.bands.length >= PEQ_MAX_BANDS} onClick={() => change({ ...draft, bands: [...draft.bands, newBand] }, true)} />
      </div>
      <OpraDialog open={panel === "opra"} onApply={apply} onClose={() => setPanel(null)} />
      <PeqImportDialog open={panel === "import"} onApply={apply} onClose={() => setPanel(null)} />
      <PeqPresetsDialog open={panel === "presets"} current={draft} onApply={apply} onClose={() => setPanel(null)} />
      </div>
      </DialogBody>
    </>
  );
}

export function PeqEditorDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const titleId = useId();
  return (
    <ModalDialog open={open} titleId={titleId} className={styles.dialog} onRequestClose={onClose}>
      <PeqEditorBody titleId={titleId} onClose={onClose} />
    </ModalDialog>
  );
}
