import { Check, Copy, KeyRound, Plus, Trash2 } from "lucide-react";
import { type FormEvent, type RefObject, useEffect, useId, useRef, useState } from "react";
import { formatDate, formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, QueryFailure, SettingRow, TextField, useMutationToast } from "../../../shared/ui";
import type { SubsonicApiKeyDTO } from "../api/decoders";
import { useCreateSubsonicApiKey, useRevealSubsonicApiKey, useRevokeSubsonicApiKey, useSubsonicApiKeys } from "../hooks/use-api-keys";
import styles from "./subsonic.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { subsonicMessages } from "../messages";

const MAX_NAME = 64;

const failureMessages = {
  get invalid_input() { return messagesFor(subsonicMessages).nameInvalid; },
  get not_found() { return messagesFor(subsonicMessages).keyRevokedAlready; },
} as const;

/** 能不能用剪贴板接口；经 http 访问局域网里的实例时浏览器不提供。 */
function clipboardAvailable(): boolean {
  return typeof navigator !== "undefined" && navigator.clipboard !== undefined;
}

/**
 * “第三方客户端”一组里的 API 密钥：标题行带“新建”图标，下面每把密钥一行（名称、创建与上次使用时间），行尾是复制和吊销。
 * 明文不进查询缓存：复制时现取；剪贴板不可用或写入失败时，改为在对话框里显示，手动复制。
 */
export function ApiKeyRows() {
  const m = useMessages(subsonicMessages);
  const keys = useSubsonicApiKeys();
  const create = useCreateSubsonicApiKey();
  const reveal = useRevealSubsonicApiKey();
  const revoke = useRevokeSubsonicApiKey();
  useMutationToast(revoke, {
    success: () => m.revoked(revoke.variables?.name ?? ""),
    failure: { title: m.revokeFailed, messages: failureMessages },
  });
  useMutationToast(reveal, { failure: { title: m.copyFailed, messages: failureMessages } });
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<SubsonicApiKeyDTO | null>(null);
  /** 剪贴板不可用时显示明文的对话框。 */
  const [shown, setShown] = useState<{ name: string; secret: string } | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const shownTitleId = useId();
  useEffect(() => {
    if (copiedId === null) return;
    const timer = window.setTimeout(() => setCopiedId(null), 2000);
    return () => window.clearTimeout(timer);
  }, [copiedId]);

  const copy = (key: SubsonicApiKeyDTO) => {
    reveal.mutate(key, {
      onSuccess: (secret) => {
        if (!clipboardAvailable()) {
          setShown({ name: key.name, secret });
          return;
        }
        navigator.clipboard.writeText(secret).then(
          () => setCopiedId(key.id),
          () => setShown({ name: key.name, secret }),
        );
      },
    });
  };

  const items = keys.data ?? [];
  return (
    <>
      <SettingRow
        label={m.apiKeys}
        description={m.apiKeysDescription}
        plainLabel
      >
        <Button
          variant="icon"
          icon={<Plus size={16} />}
          label={m.newApiKey}
          onClick={() => {
            create.reset();
            setCreating(true);
          }}
        />
      </SettingRow>
      {keys.isError ? (
        <QueryFailure query={keys} context="read" title={m.loadFailed} />
      ) : (
        items.map((key) => (
          <SettingRow
            key={key.id}
            nested
            plainLabel
            label={
              <span className={styles.keyName}>
                <KeyRound size={14} aria-hidden="true" />
                {key.name}
              </span>
            }
            description={m.keyMeta(formatDate(key.created_at), key.last_used_at === null ? null : formatDateTime(key.last_used_at))}
          >
            <span className={styles.keyActions}>
              <Button
                variant="icon"
                icon={copiedId === key.id ? <Check size={16} /> : <Copy size={16} />}
                label={copiedId === key.id ? m.copiedKey(key.name) : m.copyKey(key.name)}
                busy={reveal.isPending && reveal.variables?.id === key.id}
                onClick={() => copy(key)}
              />
              <Button
                variant="icon"
                icon={<Trash2 size={16} />}
                label={m.revokeKey(key.name)}
                disabled={revoke.isPending}
                onClick={() => {
                  revoke.reset();
                  setRevoking(key);
                }}
              />
            </span>
          </SettingRow>
        ))
      )}
      <CreateApiKeyDialog
        open={creating}
        pending={create.isPending}
        error={create.isError ? create.error : null}
        created={create.data ?? null}
        onSubmit={(name) => create.mutate(name)}
        onClose={() => {
          setCreating(false);
          create.reset();
        }}
      />
      <ModalDialog open={shown !== null} titleId={shownTitleId} size="sm" onRequestClose={() => setShown(null)}>
        {shown === null ? null : <SecretView titleId={shownTitleId} title={m.keyTitle(shown.name)} secret={shown.secret} onDone={() => setShown(null)} />}
      </ModalDialog>
      <ConfirmDialog
        open={revoking !== null}
        title={m.revokeQuestion(revoking?.name ?? "")}
        confirmLabel={m.revoke}
        pending={revoke.isPending}
        onConfirm={() => {
          if (revoking === null) return;
          const done = () => setRevoking(null);
          revoke.mutate({ id: revoking.id, name: revoking.name }, { onSuccess: done, onError: done });
        }}
        onCancel={() => setRevoking(null)}
      >
        <p>{m.revokeBody}</p>
      </ConfirmDialog>
    </>
  );
}

type CreateApiKeyDialogProps = {
  open: boolean;
  pending: boolean;
  error: unknown;
  created: { name: string; secret: string } | null;
  onSubmit: (name: string) => void;
  onClose: () => void;
};

/** 新建：填名称；成功后同一个对话框显示密钥和复制。以后随时可以在列表里再复制，所以 Esc 也能关。 */
function CreateApiKeyDialog({ open, pending, error, created, onSubmit, onClose }: CreateApiKeyDialogProps) {
  const m = useMessages(subsonicMessages);
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  return (
    <ModalDialog
      open={open}
      titleId={titleId}
      initialFocus={headingRef}
      size="sm"
      onRequestClose={() => {
        if (!pending) onClose();
      }}
    >
      {created === null ? (
        <CreateForm titleId={titleId} headingRef={headingRef} pending={pending} error={error} onSubmit={onSubmit} onCancel={onClose} />
      ) : (
        <SecretView titleId={titleId} title={m.keyCreated(created.name)} secret={created.secret} onDone={onClose} />
      )}
    </ModalDialog>
  );
}

type CreateFormProps = {
  titleId: string;
  headingRef: RefObject<HTMLHeadingElement | null>;
  pending: boolean;
  error: unknown;
  onSubmit: (name: string) => void;
  onCancel: () => void;
};

function CreateForm({ titleId, headingRef, pending, error, onSubmit, onCancel }: CreateFormProps) {
  const m = useMessages(subsonicMessages);
  const [name, setName] = useState("");
  const [nameError, setNameError] = useState<string | null>(null);
  const nameRef = useRef<HTMLInputElement>(null);

  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    const trimmed = name.trim();
    if (trimmed === "" || [...trimmed].length > MAX_NAME) {
      setNameError(failureMessages.invalid_input);
      nameRef.current?.focus();
      return;
    }
    onSubmit(trimmed);
  }

  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader titleId={titleId} title={m.newApiKey} headingRef={headingRef} onClose={onCancel} closeDisabled={pending} />
      <DialogBody>
        <TextField
          ref={nameRef}
          label={m.name}
          autoComplete="off"
          description={m.nameDescription}
          value={name}
          error={nameError}
          onChange={(event) => {
            setName(event.target.value);
            setNameError(null);
          }}
        />
        {error === null ? null : <FailureNotice error={error} context="write" messages={failureMessages} title={m.createFailed} />}
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel} disabled={pending}>
          {m.cancel}
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? m.creating : m.create}
        </Button>
      </DialogFooter>
    </form>
  );
}

/**
 * 显示一把密钥：只读文本框，点进去就全选，方便不能用剪贴板接口时手动复制；能用时框旁有复制图标。
 * 打开时焦点在文本框上并已全选。
 */
function SecretView({ titleId, title, secret, onDone }: { titleId: string; title: string; secret: string; onDone: () => void }) {
  const m = useMessages(subsonicMessages);
  const fieldId = useId();
  const fieldRef = useRef<HTMLInputElement>(null);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    fieldRef.current?.focus();
    fieldRef.current?.select();
  }, []);
  return (
    <>
      <DialogHeader titleId={titleId} title={title} />
      <DialogBody>
        <p className={styles.lead}>{m.secretLead}</p>
        <span className={styles.secretRow}>
          <label htmlFor={fieldId} className={styles.secretLabel}>
            {m.secret}
          </label>
          <input
            ref={fieldRef}
            id={fieldId}
            className={styles.secret}
            readOnly
            value={secret}
            spellCheck={false}
            onFocus={(event) => event.target.select()}
          />
          {clipboardAvailable() ? (
            <Button
              variant="icon"
              icon={copied ? <Check size={16} /> : <Copy size={16} />}
              label={copied ? m.copiedSecret : m.copySecret}
              onClick={() => {
                void navigator.clipboard.writeText(secret).then(() => setCopied(true));
              }}
            />
          ) : null}
        </span>
      </DialogBody>
      <DialogFooter>
        <Button variant="primary" onClick={onDone}>
          {m.done}
        </Button>
      </DialogFooter>
    </>
  );
}
