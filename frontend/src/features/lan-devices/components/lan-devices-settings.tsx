import { MoreHorizontal, Plus, Router, TriangleAlert } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { useMembers } from "../../members";
import { Button, CheckboxRow, ConfirmDialog, EmptyState, FailureNotice, MenuButton, QueryContent, SettingRow, SettingsGroup, Skeleton, StatusTag, Switch, TextField, useMutationToast } from "../../../shared/ui";
import type { AirPlayFormatDTO, CastFormatDTO, LanDeviceDTO, LanDeviceSettingsChange, LanDeviceSettingsDTO, SlimProtoFormatDTO } from "../api/decoders";
import { useAddLanDevice, useFinishAirPlayPairing, useLanDevices, useLanDeviceSettings, usePutAirPlayFormat, usePutCastFormat, usePutLanDeviceGrants, usePutSlimProtoFormat, useRemoveLanDevice, useStartAirPlayPairing, useUpdateLanDeviceSettings } from "../hooks/use-lan-devices";
import styles from "./lan-devices-settings.module.css";
import { messagesFor, perLocale, useMessages } from "../../../shared/i18n";
import { lanMessages } from "../messages";

const addFailures = {
  upnp: { get invalid_address() { return messagesFor(lanMessages).upnpInvalidAddress; }, get upnp_disabled() { return messagesFor(lanMessages).upnpDisabled; } },
  cast: { get invalid_address() { return messagesFor(lanMessages).castInvalidAddress; }, get cast_disabled() { return messagesFor(lanMessages).castDisabled; } },
  airplay: { get invalid_address() { return messagesFor(lanMessages).airplayInvalidAddress; }, get airplay_disabled() { return messagesFor(lanMessages).airplayDisabled; } },
} as const;

type ManualKind = keyof typeof addFailures;

const kindLabels = { upnp: "UPnP/DLNA", cast: "Google Cast", airplay: "AirPlay", slimproto: "SlimProto", sonos: "Sonos" } as const;
const codecLabels = { mp3: "MP3", aac: "AAC", flac: "FLAC" } as const;

/** AirPlay 精确对时（PTP）不可用的原因码。 */
const timingReasons: Record<string, string> = {
  get port_in_use() { return messagesFor(lanMessages).timingPortInUse; },
  get permission_denied() { return messagesFor(lanMessages).timingPermissionDenied; },
  get clock_unavailable() { return messagesFor(lanMessages).timingClockUnavailable; },
  get missing_airplay_service() { return messagesFor(lanMessages).timingMissingService; },
};

const rateFormat = perLocale((locale) => new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }));

/** 采样率写成“48 kHz”“44.1 kHz”。 */
function rateText(rate: number): string {
  return `${rateFormat().format(rate / 1000)} kHz`;
}

/** 一台设备的说明：型号、在线、格式与上限、音量是否可调、手动添加。Google Cast 的格式是管理员设定的编码。 */
function deviceDescription(device: LanDeviceDTO): string {
  const m = messagesFor(lanMessages);
  const parts = [device.model === "" ? null : device.model, device.online ? m.online : m.offline];
  const airplay = device.capabilities.airplay;
  const slim = device.capabilities.slimproto ?? null;
  if (device.kind === "sonos") {
    parts.push(m.formatMax("FLAC", rateText(device.capabilities.max_sample_rate), device.capabilities.max_bit_depth));
    if (airplay !== null) parts.push(m.alsoAirPlay);
  } else if (device.kind === "slimproto") {
    if (slim !== null && slim.firmware !== "") parts.push(`${slim.model_name === "" ? m.player : slim.model_name} ${slim.firmware}`);
    parts.push(slim?.unsupported === true ? m.flacUnsupported : m.formatMax("FLAC", rateText(device.capabilities.max_sample_rate), device.capabilities.max_bit_depth));
  } else if (device.format !== null && device.format.codec === "alac") {
    parts.push(m.formatMax("ALAC", rateText(device.format.max_sample_rate), device.format.max_bit_depth));
    if (airplay?.timing_protocol != null) parts.push(airplay.timing_protocol === "PTP" ? m.precisionTiming : m.compatMode);
    if (airplay?.timing_reason != null) parts.push(timingReasons[airplay.timing_reason] ?? m.timingUnavailable);
  } else if (device.format !== null && !("volume" in device.format)) {
    parts.push(m.codecMax(codecLabels[device.format.codec], rateText(device.format.max_sample_rate)));
  } else {
    const formats = device.capabilities.format_declared ? device.capabilities.stream_formats.map((format) => format.toUpperCase()).join(m.listJoin) : m.formatsUndeclared;
    parts.push(m.formatMax(formats, rateText(device.capabilities.max_sample_rate), device.capabilities.max_bit_depth));
  }
  if (device.capabilities.volume === "fixed") parts.push(device.kind === "slimproto" ? m.fixedVolumeSlim : m.volumeOnDevice);
  parts.push(device.address);
  return parts.filter((part) => part !== null).join(" · ");
}

/**
 * 设置 › 局域网设备（管理员）：总开关与两种协议（UPnP/DLNA、Google Cast）的开关、账号间共享，找到的设备列表，手动添加，共享关闭时按设备分配成员，Google Cast 设备的编码设置。
 * 选设备播放在播放器的设备列表里，这里只管哪些设备、给谁用。
 */
export function LanDevicesSettings() {
  const m = useMessages(lanMessages);
  const settings = useLanDeviceSettings();
  const update = useUpdateLanDeviceSettings();
  useMutationToast(update, { failure: { title: m.changeFailed } });
  const pending = update.isPending ? update.variables : undefined;
  const value = (key: keyof LanDeviceSettingsChange, current: boolean) => pending?.[key] ?? current;
  return (
    <>
      <SettingsGroup title={m.lanDevices}>
        <QueryContent query={settings} loading={<Skeleton label={m.loadingSettings} lines={2} />}>
          {(data) => (
            <>
              <SettingRow label={m.useLan} description={m.useLanDescription}>
                {({ controlId, descriptionId }) => (
                  <Switch id={controlId} aria-describedby={descriptionId} checked={value("enabled", data.enabled)} disabled={update.isPending} onChange={(enabled) => update.mutate({ enabled })} />
                )}
              </SettingRow>
              {value("enabled", data.enabled) ? (
                <>
                  <SettingRow nested label="UPnP/DLNA" description={m.upnpDescription}>
                    {({ controlId, descriptionId }) => (
                      <Switch id={controlId} aria-describedby={descriptionId} checked={value("upnp_enabled", data.upnp_enabled)} disabled={update.isPending} onChange={(on) => update.mutate({ upnp_enabled: on })} />
                    )}
                  </SettingRow>
                  <SettingRow nested label="Google Cast" description={m.castDescription}>
                    {({ controlId, descriptionId }) => (
                      <Switch id={controlId} aria-describedby={descriptionId} checked={value("cast_enabled", data.cast_enabled)} disabled={update.isPending} onChange={(on) => update.mutate({ cast_enabled: on })} />
                    )}
                  </SettingRow>
                  <SettingRow nested label="AirPlay" description={m.airplayDescription}>
                    {({ controlId, descriptionId }) => (
                      <Switch id={controlId} aria-describedby={descriptionId} checked={value("airplay_enabled", data.airplay_enabled)} disabled={update.isPending} onChange={(on) => update.mutate({ airplay_enabled: on })} />
                    )}
                  </SettingRow>
                  <SettingRow
                    nested
                    label="SlimProto"
                    description={
                      data.slimproto_unavailable === "port_in_use" && data.slimproto_enabled
                        ? m.slimPortInUse
                        : m.slimDescription
                    }
                  >
                    {({ controlId, descriptionId }) => (
                      <span className={styles.rowEnd}>
                        {data.slimproto_unavailable === "port_in_use" && data.slimproto_enabled ? <TriangleAlert size={16} className={styles.warning} aria-hidden="true" /> : null}
                        <Switch id={controlId} aria-describedby={descriptionId} checked={value("slimproto_enabled", data.slimproto_enabled)} disabled={update.isPending} onChange={(on) => update.mutate({ slimproto_enabled: on })} />
                      </span>
                    )}
                  </SettingRow>
                </>
              ) : null}
              <SettingRow label={m.shared} description={m.sharedDescription}>
                {({ controlId, descriptionId }) => (
                  <Switch id={controlId} aria-describedby={descriptionId} checked={value("shared", data.shared)} disabled={update.isPending} onChange={(shared) => update.mutate({ shared })} />
                )}
              </SettingRow>
            </>
          )}
        </QueryContent>
      </SettingsGroup>
      {settings.data === undefined ? null : <DeviceList settings={settings.data} />}
    </>
  );
}

function DeviceList({ settings }: { settings: LanDeviceSettingsDTO }) {
  const m = useMessages(lanMessages);
  const devices = useLanDevices(settings.enabled);
  const remove = useRemoveLanDevice();
  useMutationToast(remove, { failure: { title: m.removeFailed } });
  const [adding, setAdding] = useState(false);
  const [granting, setGranting] = useState<LanDeviceDTO | null>(null);
  const [formatting, setFormatting] = useState<LanDeviceDTO | null>(null);
  const [pairing, setPairing] = useState<LanDeviceDTO | null>(null);
  const addButton = (
    <Button icon={<Plus size={16} />} onClick={() => setAdding(true)} disabled={!settings.enabled}>
      {m.addManually}
    </Button>
  );
  return (
    <SettingsGroup
      title={m.devices}
      // 入口一直在标题右侧：有没有设备、开没开都在同一处，不随状态换位置（关着时停用）。
      action={addButton}
    >
      <QueryContent query={devices} loading={<Skeleton label={m.loadingDevices} lines={3} />}>
        {(items) =>
          items.length === 0 ? (
            <EmptyState compact icon={<Router />} title={m.noDevices}>
              {settings.enabled ? m.noDevicesHint : m.enableToSearch}
            </EmptyState>
          ) : (
            items.map((device) => {
              const actions = [
                ...(device.format === null ? [] : [{ id: "format", label: device.kind === "cast" ? m.encodingOf(device.name) : m.qualityOf(device.name), onSelect: () => setFormatting(device) }]),
                ...(device.capabilities.airplay?.requires_pin === true && !device.capabilities.airplay.paired ? [{ id: "pair", label: m.pairWith(device.name), onSelect: () => setPairing(device) }] : []),
                ...(settings.shared ? [] : [{ id: "grants", label: m.assignTo(device.name), onSelect: () => setGranting(device) }]),
                ...(device.manual ? [{ id: "remove", label: m.removeNamed(device.name), danger: true, onSelect: () => remove.mutate(device.udn) }] : []),
              ];
              const unavailable = device.capabilities.airplay?.unavailable_reason ?? null;
              const assigned = settings.shared ? null : device.user_ids.length === 0 ? m.adminOnly : m.assignedCount(device.user_ids.length);
              return (
                <SettingRow key={device.udn} label={device.name === "" ? m.unnamed : device.name} description={assigned === null ? deviceDescription(device) : `${deviceDescription(device)} · ${assigned}`}>
                  {() => (
                    <span className={styles.rowEnd}>
                      <StatusTag>{kindLabels[device.kind]}</StatusTag>
                      {unavailable === null ? null : <StatusTag tone="outline">{unavailable}</StatusTag>}
                      {device.capabilities.airplay?.requires_pin === true && !device.capabilities.airplay.paired ? <StatusTag>{m.needsPairing}</StatusTag> : null}
                      {device.capabilities.slimproto?.unsupported === true ? <StatusTag tone="outline">{m.unsupported}</StatusTag> : null}
                      {device.manual ? <StatusTag>{m.addManually}</StatusTag> : null}
                      {actions.length === 0 ? <span className={styles.menuSpacer} aria-hidden="true" /> : <MenuButton label={m.moreActions(device.name)} iconOnly icon={<MoreHorizontal size={18} />} actions={actions} />}
                    </span>
                  )}
                </SettingRow>
              );
            })
          )
        }
      </QueryContent>
      <AddDeviceDialog open={adding} onClose={() => setAdding(false)} />
      <GrantsDialog device={granting} onClose={() => setGranting(null)} />
      <FormatDialog device={formatting} onClose={() => setFormatting(null)} />
      <PairDialog device={pairing} onClose={() => setPairing(null)} />
    </SettingsGroup>
  );
}

function AddDeviceDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const m = useMessages(lanMessages);
  const add = useAddLanDevice();
  const [kind, setKind] = useState<ManualKind>("upnp");
  const [address, setAddress] = useState("");
  const trimmed = address.trim();
  function close() {
    setAddress("");
    setKind("upnp");
    add.reset();
    onClose();
  }
  function submit(event?: FormEvent) {
    event?.preventDefault();
    if (trimmed === "" || add.isPending) return;
    add.mutate({ kind, address: trimmed }, { onSuccess: close });
  }
  return (
    <ConfirmDialog
      open={open}
      title={m.addDeviceTitle}
      confirmLabel={m.add}
      pending={add.isPending}
      error={add.isError ? <FailureNotice error={add.error} context="write" messages={addFailures[kind]} /> : undefined}
      onCancel={close}
      onConfirm={() => submit()}
    >
      <form onSubmit={submit} className={styles.form}>
        <fieldset className={styles.choices}>
          <legend className={styles.legend}>{m.deviceType}</legend>
          {(["upnp", "cast", "airplay"] as const).map((option) => (
            <label key={option} className={styles.choice}>
              <input type="radio" name="lan-device-kind" checked={kind === option} onChange={() => setKind(option)} />
              {kindLabels[option]}
            </label>
          ))}
        </fieldset>
        <TextField label={m.deviceAddress} value={address} placeholder="192.168.1.25" autoFocus onChange={(event) => setAddress(event.target.value)} />
        <p className={styles.hint}>
          {kind === "upnp"
            ? m.upnpAddressHint
            : kind === "cast"
              ? m.castAddressHint
              : m.airplayAddressHint}
        </p>
      </form>
    </ConfirmDialog>
  );
}

function GrantsDialog({ device, onClose }: { device: LanDeviceDTO | null; onClose: () => void }) {
  return device === null ? null : <GrantsForm key={device.udn} device={device} onClose={onClose} />;
}

function GrantsForm({ device, onClose }: { device: LanDeviceDTO; onClose: () => void }) {
  const m = useMessages(lanMessages);
  const members = useMembers();
  const put = usePutLanDeviceGrants();
  const [selected, setSelected] = useState(() => new Set(device.user_ids));
  function toggle(id: string, on: boolean) {
    setSelected((current) => {
      const next = new Set(current);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  }
  return (
    <ConfirmDialog
      open
      title={m.membersFor(device.name)}
      confirmLabel={m.save}
      pending={put.isPending}
      error={put.isError ? <FailureNotice error={put.error} context="write" /> : undefined}
      onCancel={onClose}
      onConfirm={() => put.mutate({ udn: device.udn, userIds: [...selected] }, { onSuccess: onClose })}
    >
      <QueryContent query={members} loading={<Skeleton label={m.loadingMembers} lines={3} />}>
        {(items) => (
          <fieldset className={styles.members}>
            <legend className={styles.hint}>{m.adminsAlways}</legend>
            {items
              .filter((member) => member.role !== "admin" && !member.disabled)
              .map((member) => (
                <CheckboxRow key={member.id} checked={selected.has(member.id)} onChange={(event) => toggle(member.id, event.target.checked)}>
                  {member.username}
                </CheckboxRow>
              ))}
          </fieldset>
        )}
      </QueryContent>
    </ConfirmDialog>
  );
}

/** 编码设置：Google Cast 选编码与采样率，AirPlay、Sonos（其 AirPlay 端点）与 SlimProto 选音质。格式的形状按设备种类区分（Cast 与 SlimProto 都可能是 FLAC）。 */
function FormatDialog({ device, onClose }: { device: LanDeviceDTO | null; onClose: () => void }) {
  if (device === null || device.format === null) return null;
  const format = device.format;
  if ((device.kind === "airplay" || device.kind === "sonos") && format.codec === "alac") return <AirPlayFormatForm key={device.udn} device={device} format={format} onClose={onClose} />;
  if (device.kind === "slimproto" && "volume" in format) return <SlimProtoFormatForm key={device.udn} device={device} format={format} onClose={onClose} />;
  if (device.kind === "cast" && format.codec !== "alac" && !("volume" in format)) return <FormatForm key={device.udn} device={device} format={format} onClose={onClose} />;
  return null;
}

/** SlimProto 可选的采样率上限；实际只列出不超过播放器声明值的那些，服务器封顶 768 kHz。 */
const slimProtoRates = [44100, 48000, 88200, 96000, 176400, 192000, 352800, 384000, 705600, 768000] as const;
const slimProtoCeiling = 768000;

/** 一台 SlimProto 播放器的音质：采样率上限（默认跟随播放器声明）与音量方式。接功放或用解码器调音量时选固定音量，播放器按原电平输出。 */
function SlimProtoFormatForm({ device, format, onClose }: { device: LanDeviceDTO; format: SlimProtoFormatDTO; onClose: () => void }) {
  const m = useMessages(lanMessages);
  const put = usePutSlimProtoFormat();
  const declared = Math.min(device.capabilities.slimproto?.declared_max_sample_rate ?? device.capabilities.max_sample_rate, slimProtoCeiling);
  const rates = slimProtoRates.filter((rate) => rate <= declared);
  const [rate, setRate] = useState<number | null>(format.max_sample_rate);
  const [volume, setVolume] = useState(format.volume);
  return (
    <ConfirmDialog
      open
      title={m.qualityTitle(device.name)}
      confirmLabel={m.save}
      pending={put.isPending}
      error={put.isError ? <FailureNotice error={put.error} context="write" messages={{ invalid_input: m.rateUnsupported }} /> : undefined}
      onCancel={onClose}
      onConfirm={() => put.mutate({ udn: device.udn, format: { codec: "flac", max_sample_rate: rate, volume } }, { onSuccess: onClose })}
    >
      <div className={styles.form}>
        <fieldset className={styles.choices}>
          <legend className={styles.legend}>{m.rateLimitFlac}</legend>
          <label className={styles.choice}>
            <input type="radio" name="slimproto-rate" checked={rate === null} onChange={() => setRate(null)} />
            {m.followPlayer(rateText(declared))}
          </label>
          {rates.map((option) => (
            <label key={option} className={styles.choice}>
              <input type="radio" name="slimproto-rate" checked={rate === option} onChange={() => setRate(option)} />
              {rateText(option)}
            </label>
          ))}
        </fieldset>
        <fieldset className={styles.choices}>
          <legend className={styles.legend}>{m.volume}</legend>
          <label className={styles.choice}>
            <input type="radio" name="slimproto-volume" checked={volume === "number"} onChange={() => setVolume("number")} />
            {m.volumeInApp}
          </label>
          <label className={styles.choice}>
            <input type="radio" name="slimproto-volume" checked={volume === "fixed"} onChange={() => setVolume("fixed")} />
            {m.volumeFixed}
          </label>
        </fieldset>
        <p className={styles.hint}>{m.slimFormatHint}</p>
      </div>
    </ConfirmDialog>
  );
}

const airPlayQualities = [
  { id: "standard", get label() { return messagesFor(lanMessages).standardQuality; }, rate: 44100, depth: 16 },
  { id: "high", get label() { return messagesFor(lanMessages).highQuality; }, rate: 48000, depth: 24 },
] as const;

/** 一台 AirPlay 设备的音质。默认 44.1 kHz/16 位：AirPlay 1 只支持它，HomePod 在 Wi-Fi 下用 24 位可能有杂音。 */
function AirPlayFormatForm({ device, format, onClose }: { device: LanDeviceDTO; format: AirPlayFormatDTO; onClose: () => void }) {
  const m = useMessages(lanMessages);
  const put = usePutAirPlayFormat();
  const [quality, setQuality] = useState(format.max_bit_depth === 24 ? "high" : "standard");
  const chosen = airPlayQualities.find((option) => option.id === quality) ?? airPlayQualities[0];
  return (
    <ConfirmDialog
      open
      title={m.qualityTitle(device.name)}
      confirmLabel={m.save}
      pending={put.isPending}
      error={put.isError ? <FailureNotice error={put.error} context="write" messages={{ invalid_input: m.only441 }} /> : undefined}
      onCancel={onClose}
      onConfirm={() => put.mutate({ udn: device.udn, format: { codec: "alac", max_sample_rate: chosen.rate, max_bit_depth: chosen.depth } }, { onSuccess: onClose })}
    >
      <div className={styles.form}>
        <fieldset className={styles.choices}>
          <legend className={styles.legend}>{m.alacQuality}</legend>
          {airPlayQualities.map((option) => (
            <label key={option.id} className={styles.choice}>
              <input type="radio" name="airplay-quality" checked={quality === option.id} onChange={() => setQuality(option.id)} />
              {option.label}
            </label>
          ))}
        </fieldset>
        <p className={styles.hint}>{m.airplayHint}</p>
      </div>
    </ConfirmDialog>
  );
}

const pairFailures = { get pairing_expired() { return messagesFor(lanMessages).pairingExpired; } } as const;

/** Apple TV 等需要屏幕 PIN 的设备：打开对话框即请设备显示 PIN，输入后完成配对；凭据保存在服务器上，之后不再需要。 */
function PairDialog({ device, onClose }: { device: LanDeviceDTO | null; onClose: () => void }) {
  return device === null ? null : <PairForm key={device.udn} device={device} onClose={onClose} />;
}

function PairForm({ device, onClose }: { device: LanDeviceDTO; onClose: () => void }) {
  const m = useMessages(lanMessages);
  const start = useStartAirPlayPairing();
  const finish = useFinishAirPlayPairing();
  const [pin, setPin] = useState("");
  const { mutate: startPairing } = start;
  useEffect(() => {
    startPairing(device.udn);
  }, [startPairing, device.udn]);
  const trimmed = pin.trim();
  const error = start.error ?? finish.error;
  function submit(event?: FormEvent) {
    event?.preventDefault();
    if (trimmed === "" || finish.isPending || !start.isSuccess) return;
    finish.mutate({ udn: device.udn, pin: trimmed }, { onSuccess: onClose });
  }
  return (
    <ConfirmDialog
      open
      title={m.pairTitle(device.name)}
      confirmLabel={m.pair}
      pending={finish.isPending || start.isPending}
      error={error === null ? undefined : <FailureNotice error={error} context="write" messages={pairFailures} />}
      onCancel={onClose}
      onConfirm={() => submit()}
    >
      <form onSubmit={submit} className={styles.form}>
        <TextField label={m.pin} value={pin} inputMode="numeric" autoComplete="one-time-code" autoFocus onChange={(event) => setPin(event.target.value)} />
        <p className={styles.hint}>{start.isPending ? m.requestingPin : m.pinHint}</p>
      </form>
    </ConfirmDialog>
  );
}

function FormatForm({ device, format, onClose }: { device: LanDeviceDTO; format: CastFormatDTO; onClose: () => void }) {
  const m = useMessages(lanMessages);
  const put = usePutCastFormat();
  const [codec, setCodec] = useState(format.codec);
  const [rate, setRate] = useState(format.max_sample_rate);
  const rates = codec === "flac" ? [44100, 48000, 96000] : [44100, 48000];
  const effectiveRate = rates.includes(rate) ? rate : 48000;
  return (
    <ConfirmDialog
      open
      title={m.encodingTitle(device.name)}
      confirmLabel={m.save}
      pending={put.isPending}
      error={put.isError ? <FailureNotice error={put.error} context="write" /> : undefined}
      onCancel={onClose}
      onConfirm={() => put.mutate({ udn: device.udn, format: { codec, max_sample_rate: effectiveRate } }, { onSuccess: onClose })}
    >
      <div className={styles.form}>
        <fieldset className={styles.choices}>
          <legend className={styles.legend}>{m.encoding}</legend>
          {(["mp3", "aac", "flac"] as const).map((option) => (
            <label key={option} className={styles.choice}>
              <input type="radio" name="cast-codec" checked={codec === option} onChange={() => setCodec(option)} />
              {codecLabels[option]}
            </label>
          ))}
        </fieldset>
        <fieldset className={styles.choices}>
          <legend className={styles.legend}>{m.rateLimit}</legend>
          {rates.map((option) => (
            <label key={option} className={styles.choice}>
              <input type="radio" name="cast-rate" checked={effectiveRate === option} onChange={() => setRate(option)} />
              {rateText(option)}
            </label>
          ))}
        </fieldset>
        <p className={styles.hint}>{m.castHint}</p>
      </div>
    </ConfirmDialog>
  );
}
