import { Plus } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { formatDate } from "../../../shared/lib/time";
import { Button, type Column, ConfirmDialog, DataTable, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, TextField, VisuallyHidden } from "../../../shared/ui";
import type { AllowlistEntryDTO } from "../api/decoders";
import { useAddAllowlistEntry, useAllowlist, useInstanceSettings, useRemoveAllowlistEntry, useSetMembersEnabled } from "../hooks/use-agent-settings";
import styles from "./settings.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/** 管理员的“成员”一段：成员开关与成员可以连接的内网地址。后端接口本身要求管理员，改动立即生效。 */
export function MembersSection() {
  return (
    <>
      <MembersSwitch />
      <Allowlist />
    </>
  );
}

function MembersSwitch() {
  const m = useMessages(stewardMessages);
  const instance = useInstanceSettings();
  const setEnabled = useSetMembersEnabled();
  return (
    <SettingsGroup title={m.members}>
      <QueryContent query={instance} loading={<Skeleton label={m.loadingMemberSettings} lines={1} />}>
        {(data) => (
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
        )}
      </QueryContent>
      {setEnabled.isError ? <FailureNotice error={setEnabled.error} context="write" title={m.changeMembersFailed} /> : null}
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
  const columns: Column<AllowlistEntryDTO>[] = [
    { id: "host", header: m.host, rowHeader: true, cell: (entry) => entry.host },
    { id: "port", header: m.port, cell: (entry) => String(entry.port) },
    { id: "added", header: m.addedAt, cell: (entry) => formatDate(entry.created_at) },
    {
      id: "actions",
      header: m.actions,
      headerContent: <VisuallyHidden>{m.actions}</VisuallyHidden>,
      hideLabelWhenStacked: true,
      cell: (entry) => (
        <Button
          aria-label={m.removeAddressLabel(`${entry.host}:${entry.port}`)}
          disabled={remove.isPending}
          onClick={() => {
            remove.reset();
            setRemoving(entry);
          }}
        >
          {m.removeEllipsis}
        </Button>
      ),
    },
  ];
  return (
    <>
      <SettingsGroup
        title={m.privateAddresses}
        action={
          <Button
            variant="primary"
            icon={<Plus size={16} />}
            onClick={() => {
              add.reset();
              setAdding(true);
            }}
          >
            {m.addAddress}
          </Button>
        }
      >
        <p className={styles.note}>{m.privateNote}</p>
        <QueryContent query={list} loading={<Skeleton label={m.loadingAddresses} lines={2} />}>
          {(items) =>
            items.length === 0 ? (
              <p className={styles.muted}>{m.noAddresses}</p>
            ) : (
              <DataTable caption={m.privateAddresses} columns={columns} rows={items} rowKey={(entry) => `${entry.host}:${entry.port}`} />
            )
          }
        </QueryContent>
        {remove.isError && removing === null ? <FailureNotice error={remove.error} context="write" title={m.removeFailed} /> : null}
      </SettingsGroup>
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
