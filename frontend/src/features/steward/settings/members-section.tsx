import { Plus, Trash2 } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { formatDate } from "../../../shared/lib/time";
import { Button, ConfirmDialog, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, TextField, useMutationToast } from "../../../shared/ui";
import type { AllowlistEntryDTO } from "../api/decoders";
import { useAddAllowlistEntry, useAllowlist, useInstanceSettings, useRemoveAllowlistEntry, useSetMembersEnabled } from "../hooks/use-agent-settings";
import styles from "./settings.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/** 管理员的“成员”一组：成员开关，启用时下面是成员可以连接的内网地址。后端接口本身要求管理员，改动立即生效。 */
export function MembersSection() {
  const m = useMessages(stewardMessages);
  const instance = useInstanceSettings();
  const setEnabled = useSetMembersEnabled();
  useMutationToast(setEnabled, { failure: { title: m.changeMembersFailed } });
  return (
    <SettingsGroup title={m.members}>
      <QueryContent query={instance} loading={<Skeleton label={m.loadingMemberSettings} lines={1} />}>
        {(data) => (
          <>
            <SettingRow label={m.allowMembers} description={m.allowMembersHint}>
              {({ controlId, descriptionId }) => (
                <Switch
                  id={controlId}
                  aria-describedby={descriptionId}
                  checked={setEnabled.isPending ? setEnabled.variables : data.members_enabled}
                  disabled={setEnabled.isPending}
                  onChange={(checked) => setEnabled.mutate(checked)}
                />
              )}
            </SettingRow>
            {data.members_enabled ? <Allowlist /> : null}
          </>
        )}
      </QueryContent>
    </SettingsGroup>
  );
}

/** 放行名单：主机按域名或 IP（不带端口与方括号），端口 1–65535。 */
function validHost(host: string): boolean {
  // 只有一个冒号是“主机:端口”的写法；IPv6 至少有两个冒号。
  return host !== "" && !/[\s/[\]]/.test(host) && host.split(":").length !== 2;
}

function Allowlist() {
  const m = useMessages(stewardMessages);
  const list = useAllowlist();
  const add = useAddAllowlistEntry();
  const remove = useRemoveAllowlistEntry();
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<AllowlistEntryDTO | null>(null);
  useMutationToast(remove, { failure: { title: m.removeFailed } });
  return (
    <>
      <SettingRow label={m.privateAddresses} description={m.privateNote} plainLabel>
        <Button
          icon={<Plus size={16} />}
          onClick={() => {
            add.reset();
            setAdding(true);
          }}
        >
          {m.addAddress}
        </Button>
      </SettingRow>
      <QueryContent query={list} loading={<Skeleton label={m.loadingAddresses} lines={1} />}>
        {(items) =>
          items.length === 0 ? null : (
            <ul className={styles.addresses} aria-label={m.privateAddresses} data-settings-flush="">
              {items.map((entry) => (
                <li key={`${entry.host}:${entry.port}`}>
                  <span className={styles.address}>{entry.host.includes(":") ? `[${entry.host}]:${entry.port}` : `${entry.host}:${entry.port}`}</span>
                  <span className={styles.muted}>{formatDate(entry.created_at)}</span>
                  <Button
                    variant="icon"
                    icon={<Trash2 size={16} />}
                    label={m.removeAddressLabel(`${entry.host}:${entry.port}`)}
                    disabled={remove.isPending}
                    onClick={() => setRemoving(entry)}
                  />
                </li>
              ))}
            </ul>
          )
        }
      </QueryContent>
      {/* 每次打开都是新的表单。 */}
      {adding ? (
        <AddAddressDialog pending={add.isPending} error={add.isError ? add.error : null} onClose={() => setAdding(false)} onSubmit={(entry) => add.mutate(entry, { onSuccess: () => setAdding(false) })} />
      ) : null}
      <ConfirmDialog
        open={removing !== null}
        title={m.removeAddressTitle(`${removing?.host ?? ""}:${removing?.port ?? ""}`)}
        confirmLabel={m.remove}
        pending={remove.isPending}
        onCancel={() => setRemoving(null)}
        onConfirm={() => {
          if (removing === null) return;
          const done = () => setRemoving(null);
          remove.mutate({ host: removing.host, port: removing.port }, { onSuccess: done, onError: done });
        }}
      >
        <p>{m.removeAddressBody}</p>
      </ConfirmDialog>
    </>
  );
}

function AddAddressDialog({
  pending,
  error,
  onClose,
  onSubmit,
}: {
  pending: boolean;
  error: unknown;
  onClose: () => void;
  onSubmit: (entry: { host: string; port: number }) => void;
}) {
  const m = useMessages(stewardMessages);
  const titleId = useId();
  const hostRef = useRef<HTMLInputElement>(null);
  const [host, setHost] = useState("");
  const [port, setPort] = useState("");
  const [touched, setTouched] = useState(false);
  const hostValue = host.trim();
  const portValue = Number(port);
  const hostError = touched && !validHost(hostValue) ? m.hostError : null;
  const portError = touched && !(Number.isInteger(portValue) && portValue >= 1 && portValue <= 65535) ? m.portError : null;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (!validHost(hostValue) || !(Number.isInteger(portValue) && portValue >= 1 && portValue <= 65535)) return;
    onSubmit({ host: hostValue, port: portValue });
  };
  const close = () => {
    if (!pending) onClose();
  };
  return (
    <ModalDialog open titleId={titleId} initialFocus={hostRef} size="sm" onRequestClose={close}>
      <form onSubmit={submit} noValidate>
        <DialogHeader titleId={titleId} title={m.addAddressTitle} onClose={close} closeDisabled={pending} />
        <DialogBody>
          <TextField ref={hostRef} label={m.host} value={host} autoComplete="off" spellCheck={false} error={hostError} onChange={(event) => setHost(event.target.value)} />
          <TextField label={m.port} value={port} inputMode="numeric" autoComplete="off" error={portError} onChange={(event) => setPort(event.target.value)} />
          {error === null ? null : (
            <FailureNotice error={error} context="write" title={m.addFailed} messages={{ invalid_input: m.hostPortInvalid }} />
          )}
        </DialogBody>
        <DialogFooter>
          <Button onClick={close} disabled={pending}>
            {m.cancel}
          </Button>
          <Button type="submit" variant="primary" busy={pending}>
            {m.add}
          </Button>
        </DialogFooter>
      </form>
    </ModalDialog>
  );
}
