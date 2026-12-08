import { ArrowRightLeft, AudioWaveform, Group, MonitorSpeaker, Pencil, Speaker, Trash2, Unlink, X } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { cx } from "../../../shared/lib/class-names";
import { AnchoredPopover, Button, ConfirmDialog, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, StatusTag, TextField } from "../../../shared/ui";
import { usePlayer, usePlayerSelector } from "../player-provider";
import type { PlaybackDeviceRow } from "../zones/controller";
import { UPNP_SAMPLE_RATES } from "../zones/model";
import { GroupDialog } from "./group-panel";
import { rejectionLabels } from "./player-labels";
import { useStreamStale } from "./use-stream-stale";
import styles from "./device-picker.module.css";
import { messagesFor, perLocale, useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

const rateFormat = perLocale((locale) => new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }));

const failureMessages = { get zone_offline() { return rejectionLabels.zone_offline; }, get device_grouped() { return rejectionLabels.device_grouped; }, get device_online() { return messagesFor(playerMessages).pickerDeviceOnline; } } as const;
const MAX_NAME_LENGTH = 64;

/** 一行的第二行：离线、在别的设备的组里、别人正在用（局域网设备）、没有曲目、正在放的曲名或“已暂停”。 */
function stateText(row: PlaybackDeviceRow, leaderName: string | null): string {
  const m = messagesFor(playerMessages);
  const { device, zone } = row;
  if (!device.online) return m.offline;
  if (leaderName !== null) return m.inGroupOf(leaderName);
  if (device.lan?.unavailableReason != null) return device.lan.unavailableReason;
  if (row.occupant !== null) return m.inUseBy(row.occupant);
  if (zone === null || zone.current === null) return m.notPlaying;
  return zone.intent === "play" ? zone.current.track.title : m.paused;
}

/**
 * “播放设备”按钮：只有图标，点开设备列表。控制本机时是普通图标；控制别的设备时图标用强调色、右上角一个小圆点，
 * 读屏名与悬停提示写“正在控制：设备名”（不只靠颜色）。窄屏迷你栏由 PlayerBar 决定入口是否显示。
 */
export function DeviceButton({ className }: { className?: string | undefined }) {
  const m = useMessages(playerMessages);
  const remoteName = usePlayerSelector((snapshot) => (snapshot.isLocal || snapshot.device === null ? null : snapshot.device.name));
  const stale = useStreamStale();
  const [anchor, setAnchor] = useState<DOMRect | null>(null);
  const name = remoteName === null ? m.playbackDevice : m.controlling(remoteName);
  const label = stale ? m.disconnected(name) : name;
  return <span className={cx(styles.device, className)} data-remote={remoteName === null ? undefined : ""} data-stale={stale ? "" : undefined}>
    <Button variant="icon" icon={<MonitorSpeaker size={18} />} label={label} onClick={(event) => setAnchor(event.currentTarget.getBoundingClientRect())} />
    <DeviceDialog anchor={anchor} onClose={() => setAnchor(null)} />
  </span>;
}

/**
 * 设备列表弹层：桌面在按钮上方（播放栏）；按钮在视口上半部时（全屏播放器右上角）改在按钮下方。窄屏从底部弹出。
 * 点一行即控制那台设备；行内可以转移、改名，离线的还能转到本机或删除。
 */
function DeviceDialog({ anchor, onClose }: { anchor: DOMRect | null; onClose: () => void }) {
  const titleId = useId();
  return <AnchoredPopover anchor={anchor} titleId={titleId} onClose={onClose} width={340}>
    <div className={styles.content}><DeviceList titleId={titleId} onClose={onClose} /></div>
  </AnchoredPopover>;
}

function DeviceList({ titleId, onClose }: { titleId: string; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const { engine, snapshot } = usePlayer();
  const heading = useRef<HTMLHeadingElement>(null);
  const [error, setError] = useState<unknown>(null);
  const [renaming, setRenaming] = useState<PlaybackDeviceRow | null>(null);
  const [deleting, setDeleting] = useState<PlaybackDeviceRow | null>(null);
  const [deletePending, setDeletePending] = useState(false);
  const [deleteError, setDeleteError] = useState<unknown>(null);
  const source = snapshot.zone;
  const localZoneId = snapshot.devices.find((row) => row.isLocal)?.device.zoneId;
  // 局域网设备要先“激活”（服务器为它认领输出）；别人在用时先确认接管。then 是激活之后要做的事（控制它，或把播放转过去）。
  const [takeover, setTakeover] = useState<{ row: PlaybackDeviceRow; who: string; then: () => Promise<void> } | null>(null);
  const [takeoverPending, setTakeoverPending] = useState(false);
  const [rateRow, setRateRow] = useState<PlaybackDeviceRow | null>(null);
  const [groupLeader, setGroupLeader] = useState<string | null>(null);

  function activate(row: PlaybackDeviceRow, then: () => Promise<void>) {
    setError(null);
    if (row.occupant !== null) {
      setTakeover({ row, who: m.usingDevice(row.occupant), then });
      return;
    }
    engine.activateDevice(row.device.deviceId, false).then(then).then(onClose, (failure: unknown) => {
      // 列表刷新前别人刚开始用：改为确认接管。
      const busy = failureOf(failure);
      if (isHttpFailure(busy, 409, "device_busy")) setTakeover({ row, who: busy?.kind === "http" ? busy.message : m.otherMemberUsing, then });
      else setError(failure);
    });
  }
  function confirmTakeover() {
    if (takeover === null) return;
    setTakeoverPending(true);
    engine.activateDevice(takeover.row.device.deviceId, true).then(takeover.then).then(() => {
      setTakeover(null);
      onClose();
    }, (failure: unknown) => {
      setTakeover(null);
      setError(failure);
    }).finally(() => setTakeoverPending(false));
  }
  function select(row: PlaybackDeviceRow) {
    if (row.device.lan !== null) {
      activate(row, async () => {});
      return;
    }
    engine.setControlTarget(row.device.zoneId);
    onClose();
  }
  function transferTo(row: PlaybackDeviceRow, sourceZoneId: string) {
    if (row.device.lan !== null) {
      activate(row, () => engine.transfer(sourceZoneId, row.device.zoneId));
      return;
    }
    transfer(sourceZoneId, row.device.zoneId);
  }

  function transfer(sourceZoneId: string, targetZoneId: string) {
    setError(null);
    engine.transfer(sourceZoneId, targetZoneId).then(onClose, setError);
  }
  function leaveGroup(leaderZoneId: string, deviceId: string) {
    setError(null);
    engine.removeGroupMember(leaderZoneId, deviceId).catch(setError);
  }
  function confirmDelete() {
    if (deleting === null) return;
    setDeletePending(true);
    setDeleteError(null);
    engine.deleteDevice(deleting.device.deviceId).then(() => {
      setDeleting(null);
      queueMicrotask(() => heading.current?.focus());
    }, setDeleteError).finally(() => setDeletePending(false));
  }

  return <>
    <div className={styles.header}>
      <h2 ref={heading} id={titleId} tabIndex={-1} className={styles.title}>{m.playbackDevice}</h2>
      <Button variant="icon" icon={<X size={16} />} label={m.close} onClick={onClose} />
    </div>
    {error === null ? null : <FailureNotice error={error} messages={failureMessages} />}
    <ul role="list" className={styles.list}>
      {snapshot.devices.map((row) => {
        const { device, zone } = row;
        // 作为成员在别的设备的组里：不能单独选用，只能移出组。
        const memberOf = device.group?.role === "member" ? device.group.zoneId : null;
        const leaderName = memberOf === null ? null : (snapshot.devices.find((item) => item.device.zoneId === memberOf)?.device.name ?? m.anotherDevice);
        const groupSize = zone?.group == null ? 0 : zone.group.members.length + 1;
        const canGroup = device.groupProtocols.length > 0 && device.online && memberOf === null && (row.isTarget || groupSize > 0);
        const text = <><span className={styles.name}>{device.lan === null ? null : <Speaker size={14} aria-hidden="true" className={styles.kindIcon} />}<span className={styles.nameText}>{device.name}</span>{row.isLocal ? <StatusTag>{m.thisDevice}</StatusTag> : null}{device.lan === null ? null : <StatusTag>{device.kind === "cast" ? "Google Cast" : device.kind === "airplay" ? "AirPlay" : device.kind === "slimproto" ? "SlimProto" : m.lan}</StatusTag>}</span><span className={styles.state}>{stateText(row, leaderName)}</span></>;
        // 转到这台设备：把正在控制的播放区转过来；离线的设备可以转到本机接着放。
        const transferHere = device.online && !row.isTarget && memberOf === null && source !== null && source.current !== null ? source.zoneId : null;
        const transferToLocal = !device.online && zone !== null && zone.current !== null && localZoneId !== undefined ? zone.zoneId : null;
        return <li key={device.deviceId} className={styles.row} aria-current={row.isTarget ? "true" : undefined}>
          {device.online && device.lan?.unavailableReason == null && memberOf === null
            ? <button type="button" className={styles.select} aria-pressed={row.isTarget} onClick={() => select(row)}>{text}</button>
            : <div className={styles.select}>{text}</div>}
          <div className={styles.actions} role="group" aria-label={m.deviceActions(device.name)}>
            {canGroup ? <span className={styles.groupButton} data-grouped={groupSize > 0 ? "" : undefined}><Button variant="icon" icon={<Group size={16} />} label={groupSize > 0 ? m.groupCount(groupSize) : m.group} onClick={() => setGroupLeader(device.deviceId)} /></span> : null}
            {memberOf === null ? null : <Button variant="icon" icon={<Unlink size={16} />} label={m.leaveGroup} onClick={() => leaveGroup(memberOf, device.deviceId)} />}
            {transferHere === null ? null : <Button variant="icon" icon={<ArrowRightLeft size={16} />} label={m.transferHere} onClick={() => transferTo(row, transferHere)} />}
            {transferToLocal === null || localZoneId === undefined ? null : <Button variant="icon" icon={<ArrowRightLeft size={16} />} label={m.transferToLocal} onClick={() => transfer(transferToLocal, localZoneId)} />}
            {/* Google Cast 与 AirPlay 的格式由管理员在“局域网设备”里按设备设置。 */}
            {device.lan === null || device.kind !== "upnp" ? null : <Button variant="icon" icon={<AudioWaveform size={16} />} label={m.rateLimit} onClick={() => setRateRow(row)} />}
            <Button variant="icon" icon={<Pencil size={16} />} label={m.rename} onClick={() => setRenaming(row)} />
            {/* 最右一格固定留给“删除”（只有离线设备有），没有时空着：各行的改名与左边的图标上下对齐，换控制目标时也不跳列。 */}
            {device.online ? <span className={styles.slot} aria-hidden="true" /> : <Button variant="icon" icon={<Trash2 size={16} />} label={m.delete} onClick={() => { setDeleteError(null); setDeleting(row); }} />}
          </div>
        </li>;
      })}
    </ul>
    <RenameDialog row={renaming} onClose={() => setRenaming(null)} />
    <GroupDialog leaderDeviceId={groupLeader} onClose={() => setGroupLeader(null)} />
    <ConfirmDialog
      open={takeover !== null}
      title={m.takeOver(takeover?.row.device.name ?? "")}
      confirmLabel={m.takeOverConfirm}
      pending={takeoverPending}
      onCancel={() => setTakeover(null)}
      onConfirm={confirmTakeover}
    ><p>{m.takeOverBody(takeover?.who ?? "")}</p></ConfirmDialog>
    {rateRow === null ? null : <SampleRateDialog key={rateRow.device.deviceId} row={rateRow} onClose={() => setRateRow(null)} />}
    <ConfirmDialog
      open={deleting !== null}
      title={m.deleteNamedQuestion(deleting?.device.name ?? "")}
      confirmLabel={m.delete}
      pending={deletePending}
      error={deleteError === null ? undefined : <FailureNotice error={deleteError} messages={failureMessages} />}
      onCancel={() => setDeleting(null)}
      onConfirm={confirmDelete}
    ><p>{m.deleteQueueBody}</p></ConfirmDialog>
  </>;
}

function RenameDialog({ row, onClose }: { row: PlaybackDeviceRow | null; onClose: () => void }) {
  const titleId = useId();
  return <ModalDialog open={row !== null} titleId={titleId} onRequestClose={onClose} size="sm">
    {row === null ? null : <RenameForm key={row.device.deviceId} row={row} titleId={titleId} onClose={onClose} />}
  </ModalDialog>;
}

function RenameForm({ row, titleId, onClose }: { row: PlaybackDeviceRow; titleId: string; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const { engine } = usePlayer();
  const [name, setName] = useState(row.device.name);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const trimmed = name.trim();
  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending || trimmed === "") return;
    if (trimmed === row.device.name) {
      onClose();
      return;
    }
    setPending(true);
    setError(null);
    engine.renameDevice(row.device.deviceId, trimmed).then(onClose, (failure: unknown) => {
      setError(failure);
      setPending(false);
    });
  }
  return <form onSubmit={submit}>
    <DialogHeader titleId={titleId} title={m.rename} onClose={onClose} closeDisabled={pending} />
    <DialogBody>
      <TextField label={m.deviceName} value={name} maxLength={MAX_NAME_LENGTH} autoFocus onChange={(event) => setName(event.target.value)} />
      {error === null ? null : <FailureNotice error={error} />}
    </DialogBody>
    <DialogFooter>
      <Button onClick={onClose} disabled={pending}>{m.cancel}</Button>
      <Button type="submit" variant="primary" busy={pending} disabled={trimmed === ""}>{m.save}</Button>
    </DialogFooter>
  </form>;
}

/** 局域网设备的采样率上限：设备声明不了自己支持多高的采样率，默认 48 kHz，设备支持更高时可以调高。 */
function SampleRateDialog({ row, onClose }: { row: PlaybackDeviceRow; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const { engine } = usePlayer();
  const current = row.device.lan?.maxSampleRate ?? 48000;
  const [rate, setRate] = useState<number>(current);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const name = useId();
  function save() {
    if (rate === current) {
      onClose();
      return;
    }
    setPending(true);
    setError(null);
    engine.setDeviceSampleRate(row.device.deviceId, rate).then(onClose, (failure: unknown) => {
      setError(failure);
      setPending(false);
    });
  }
  return <ConfirmDialog open title={m.rateLimitOf(row.device.name)} confirmLabel={m.save} pending={pending} error={error === null ? undefined : <FailureNotice error={error} />} onCancel={onClose} onConfirm={save}>
    <p id={`${name}-note`} className={styles.ratesNote}>{m.rateLimitNote(row.device.lan?.formatDeclared === false)}</p>
    <fieldset className={styles.rates} aria-describedby={`${name}-note`}>
      <legend className={styles.visuallyHidden}>{m.rateLimit}</legend>
      {UPNP_SAMPLE_RATES.map((value) => <label key={value} className={styles.rate}>
        <input type="radio" name={name} value={value} checked={rate === value} onChange={() => setRate(value)} />
        {rateFormat().format(value / 1000)} kHz
      </label>)}
    </fieldset>
  </ConfirmDialog>;
}
