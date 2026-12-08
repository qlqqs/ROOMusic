import { AudioLines, Clock, Crown, LoaderCircle, Lock, type LucideIcon, Plus, Timer, Unlink, Unplug, Volume1, VolumeX, WifiOff } from "lucide-react";
import { type ReactNode, useId, useState } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { Button, ConfirmDialog, DialogBody, DialogHeader, FailureNotice, ModalDialog, StatusTag, useTooltip } from "../../../shared/ui";
import { usePlayer } from "../player-provider";
import type { PlaybackDeviceRow } from "../zones/controller";
import { type Device, type GroupMemberState, groupRoute } from "../zones/model";
import { groupMemberStateLabels, lanKindLabel } from "./player-labels";
import styles from "./group-panel.module.css";
import { messagesFor, punct, useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

/** 每组最多 8 台（含主设备），与服务端一致。 */
const MAX_GROUP_DEVICES = 8;
const SYNC_DELAY_LIMIT = 500;

const failureMessages = {
  get group_full() { return messagesFor(playerMessages).groupGroupFull; },
  get device_grouped() { return messagesFor(playerMessages).groupDeviceGrouped; },
  get group_unsupported() { return messagesFor(playerMessages).groupGroupUnsupported; },
  get zone_offline() { return messagesFor(playerMessages).groupZoneOffline; },
} as const;

const stateIcons: Record<GroupMemberState, LucideIcon> = { active: AudioLines, joining: LoaderCircle, waiting: Clock, dropped: Unplug, offline: WifiOff, busy: Lock };

/** 编组面板：leaderDeviceId 是主设备；为 null 时关闭。 */
export function GroupDialog({ leaderDeviceId, onClose }: { leaderDeviceId: string | null; onClose: () => void }) {
  const titleId = useId();
  return <ModalDialog open={leaderDeviceId !== null} titleId={titleId} onRequestClose={onClose} size="sm" className={styles.dialog}>
    {leaderDeviceId === null ? null : <GroupPanel leaderDeviceId={leaderDeviceId} titleId={titleId} onClose={onClose} />}
  </ModalDialog>;
}

/** 悬停提示：给不是按钮的图标与控件（状态图标、禁用的滑块）用。 */
function Hint({ text, className, children }: { text: string; className?: string | undefined; children: ReactNode }) {
  const tip = useTooltip(text);
  return <span className={className} {...tip.triggerProps}>{children}{tip.tooltip}</span>;
}

/**
 * 上部是组内设备（主设备在前）：标题旁是组当前的同步方式；各台的状态、音量与同步微调（Sonos 自己同步时没有微调），成员可以移出。
 * 下部是可以加入的设备：与组内所有设备有共同编组协议、在线、不在任何组里的可见设备；加入后同步方式会变的，名字下方写明。
 * 别人在用的设备先确认接管。
 */
function GroupPanel({ leaderDeviceId, titleId, onClose }: { leaderDeviceId: string; titleId: string; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const { engine, snapshot } = usePlayer();
  const [error, setError] = useState<unknown>(null);
  const [pending, setPending] = useState<string | null>(null);
  const [takeover, setTakeover] = useState<{ row: PlaybackDeviceRow; who: string } | null>(null);
  const [takeoverPending, setTakeoverPending] = useState(false);
  const leader = snapshot.devices.find((row) => row.device.deviceId === leaderDeviceId);
  const zone = leader?.zone ?? null;
  const members = zone?.group?.members ?? [];
  const memberIds = new Set(members.map((member) => member.deviceId));
  // 组内全部设备共有的协议；候选设备至少支持其中一种才能加入。
  const protocols = members.reduce<readonly string[]>((shared, member) => {
    const device = snapshot.devices.find((row) => row.device.deviceId === member.deviceId)?.device;
    return device === undefined ? shared : shared.filter((protocol) => device.groupProtocols.includes(protocol));
  }, leader?.device.groupProtocols ?? []);
  const candidates = snapshot.devices.filter(({ device }) => device.groupProtocols.some((protocol) => protocols.includes(protocol)) && device.online && device.group === null && device.lan?.unavailableReason == null
    && device.deviceId !== leaderDeviceId && !memberIds.has(device.deviceId));
  const route = zone?.group?.protocol ?? groupRoute(protocols);
  // 加入这台后组会改用的同步方式；与现在不同时提示切换会短暂停顿。
  const routeAfter = (device: Device) => groupRoute(protocols.filter((protocol) => device.groupProtocols.includes(protocol)));
  const full = members.length + 1 >= MAX_GROUP_DEVICES;
  const rowOf = (deviceId: string) => snapshot.devices.find((row) => row.device.deviceId === deviceId);

  function join(row: PlaybackDeviceRow) {
    if (zone === null) return;
    setError(null);
    if (row.occupant !== null) {
      setTakeover({ row, who: m.usingDevice(row.occupant) });
      return;
    }
    setPending(row.device.deviceId);
    engine.addGroupMember(zone.zoneId, row.device.deviceId, false).catch((failure: unknown) => {
      // 列表刷新前别人刚开始用：改为确认接管。
      const busy = failureOf(failure);
      if (isHttpFailure(busy, 409, "device_busy")) setTakeover({ row, who: busy?.kind === "http" ? busy.message : m.otherMemberUsing });
      else setError(failure);
    }).finally(() => setPending(null));
  }
  function confirmTakeover() {
    if (takeover === null || zone === null) return;
    setTakeoverPending(true);
    engine.addGroupMember(zone.zoneId, takeover.row.device.deviceId, true).catch(setError).finally(() => {
      setTakeover(null);
      setTakeoverPending(false);
    });
  }
  function remove(deviceId: string) {
    if (zone === null) return;
    setError(null);
    setPending(deviceId);
    engine.removeGroupMember(zone.zoneId, deviceId).catch(setError).finally(() => setPending(null));
  }

  return <>
    <DialogHeader titleId={titleId} title={m.groupTitle(leader === undefined ? null : leader.device.name)} onClose={onClose} />
    <DialogBody>
    {error === null ? null : <FailureNotice error={error} messages={failureMessages} />}
    {leader === undefined ? <p className={styles.note}>{m.deviceUnavailable}</p> : <>
      <section className={styles.section} aria-labelledby={`${titleId}-members`}>
        <div className={styles.sectionHead}>
          <h3 id={`${titleId}-members`} className={styles.sectionTitle}>{m.groupMembers}</h3>
          {route === null ? null : <Hint text={m.routeHint(route)}><StatusTag><span className={styles.visuallyHidden}>{m.syncMethod}</span>{lanKindLabel(route)}</StatusTag></Hint>}
        </div>
        <ul role="list" className={styles.list}>
          <MemberRow device={leader.device} leader trimmable={route !== "sonos"} />
          {members.map((member) => {
            const row = rowOf(member.deviceId);
            return <MemberRow key={member.deviceId} device={row?.device ?? null} state={member.state} trimmable={route !== "sonos"} pending={pending === member.deviceId} onRemove={() => remove(member.deviceId)} />;
          })}
        </ul>
      </section>
      <section className={styles.section} aria-labelledby={`${titleId}-candidates`}>
        <h3 id={`${titleId}-candidates`} className={styles.sectionTitle}>{m.canJoin}</h3>
        {candidates.length === 0 ? <p className={styles.note}>{m.noCandidates}</p>
          : full ? <p className={styles.note}>{m.groupFull(MAX_GROUP_DEVICES)}</p>
          : <ul role="list" className={styles.list}>
            {candidates.map((row) => {
              const after = routeAfter(row.device);
              return <li key={row.device.deviceId} className={styles.candidate}>
              <span className={styles.candidateName}>
                <span className={styles.nameText}>{row.device.name}</span>
                {row.occupant === null ? null : <span className={styles.occupant}>{m.inUseBy(row.occupant)}</span>}
                {after === null || after === route ? null : <span className={styles.occupant}>{m.switchesRoute(lanKindLabel(after))}</span>}
              </span>
              <Button variant="icon" icon={<Plus size={16} />} label={m.joinNamed(row.device.name)} tooltip={m.join} busy={pending === row.device.deviceId} onClick={() => join(row)} />
            </li>;
            })}
          </ul>}
      </section>
    </>}
    <p className={styles.footnote}>{route === "sonos" ? m.groupFootnoteSonos : m.groupFootnote}</p>
    <ConfirmDialog
      open={takeover !== null}
      title={m.takeOver(takeover?.row.device.name ?? "")}
      confirmLabel={m.takeOverConfirm}
      pending={takeoverPending}
      onCancel={() => setTakeover(null)}
      onConfirm={confirmTakeover}
    ><p>{m.takeOverBody(takeover?.who ?? "")}</p></ConfirmDialog>
    </DialogBody>
  </>;
}

/** 组内的一台：主设备标皇冠，成员标状态；看不到的成员（例如被收回授权）只剩移出按钮。trimmable 为 false 时（Sonos 自己同步）不显示同步微调。 */
function MemberRow({ device, leader = false, state, trimmable, pending = false, onRemove }: { device: Device | null; leader?: boolean; state?: GroupMemberState; trimmable: boolean; pending?: boolean; onRemove?: () => void }) {
  const m = useMessages(playerMessages);
  const { engine } = usePlayer();
  const name = device?.name ?? m.hiddenDevice;
  const StateIcon = state === undefined ? null : stateIcons[state];
  const stateLabel = state === undefined ? null : groupMemberStateLabels[state];
  return <li className={styles.member}>
    <div className={styles.memberHead}>
      {leader
        ? <Hint text={m.mainDevice} className={styles.stateIcon}><Crown size={14} aria-hidden="true" /><span className={styles.visuallyHidden}>{m.mainDevicePrefix}</span></Hint>
        : StateIcon === null || stateLabel === null ? null
        : <Hint text={stateLabel} className={styles.stateIcon} ><StateIcon size={14} aria-hidden="true" data-state={state} /><span className={styles.visuallyHidden}>{stateLabel}{punct().colon}</span></Hint>}
      <span className={styles.nameText}>{name}</span>
      {onRemove === undefined ? null : <Button variant="icon" icon={<Unlink size={16} />} label={m.removeFromGroupNamed(name)} tooltip={m.removeFromGroup} busy={pending} onClick={onRemove} />}
    </div>
    {device === null ? null : <div className={styles.controls}>
      <VolumeSlider device={device} volume={engine.volumeOf(device)} onChange={(volume) => engine.setDeviceVolume(device.deviceId, volume)} />
      {trimmable ? <SyncDelayField device={device} /> : null}
    </div>}
  </li>;
}

function VolumeSlider({ device, volume, onChange }: { device: Device; volume: { volume: number; muted: boolean }; onChange: (volume: number) => void }) {
  const m = useMessages(playerMessages);
  const percent = `${Math.round(volume.volume * 100)}%`;
  const Icon = volume.muted || volume.volume === 0 ? VolumeX : Volume1;
  const slider = <input type="range" className={styles.slider} aria-label={m.volumeOf(device.name)} aria-valuetext={device.volumeControllable ? (volume.muted ? m.mutedPercent(percent) : percent) : m.fixedVolume}
    min={0} max={1} step={0.01} value={volume.volume} disabled={!device.volumeControllable} data-muted={volume.muted ? "" : undefined} onChange={(event) => onChange(Number(event.target.value))} />;
  return <Hint text={device.volumeControllable ? percent : m.fixedVolume} className={styles.volume}>
    <Icon size={14} aria-hidden="true" className={styles.controlIcon} />
    {slider}
  </Hint>;
}

/** 同步微调：输入毫秒数，离开输入框或回车时保存；超出范围的值不发出。 */
function SyncDelayField({ device }: { device: Device }) {
  const m = useMessages(playerMessages);
  const { engine } = usePlayer();
  const id = useId();
  const saved = device.syncDelayMs ?? 0;
  const [draft, setDraft] = useState<string | null>(null);
  const [invalid, setInvalid] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  function commit() {
    if (draft === null || busy) return;
    const value = Number(draft.trim());
    if (draft.trim() === "" || !Number.isInteger(value) || Math.abs(value) > SYNC_DELAY_LIMIT) {
      setInvalid(true);
      return;
    }
    setInvalid(false);
    if (value === saved) {
      setDraft(null);
      return;
    }
    setBusy(true);
    setError(null);
    engine.setSyncDelay(device.deviceId, value).then(() => setDraft(null), setError).finally(() => setBusy(false));
  }
  return <div className={styles.delay}>
    <Hint text={m.syncTrimHint} className={styles.delayInput}>
      <Timer size={14} aria-hidden="true" className={styles.controlIcon} />
      <input
        type="number"
        inputMode="numeric"
        className={styles.number}
        aria-label={m.syncTrimOf(device.name)}
        aria-describedby={`${id}-hint`}
        aria-invalid={invalid ? true : undefined}
        aria-busy={busy ? true : undefined}
        min={-SYNC_DELAY_LIMIT}
        max={SYNC_DELAY_LIMIT}
        step={1}
        value={draft ?? String(saved)}
        onChange={(event) => {
          setDraft(event.target.value);
          setInvalid(false);
        }}
        onBlur={commit}
        onKeyDown={(event) => {
          if (event.key === "Enter") commit();
          if (event.key === "Escape" && draft !== null) {
            // 撤回未保存的输入；Esc 不再关闭整个面板。
            event.preventDefault();
            setDraft(null);
            setInvalid(false);
          }
        }}
      />
      <span className={styles.unit} aria-hidden="true">ms</span>
    </Hint>
    <span id={`${id}-hint`} className={styles.visuallyHidden}>{m.syncTrimRange}</span>
    {invalid ? <p className={styles.fieldError}>{m.syncTrimInvalid}</p> : null}
    {error === null ? null : <FailureNotice error={error} />}
  </div>;
}
