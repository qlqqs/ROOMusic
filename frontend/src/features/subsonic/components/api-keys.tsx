import { Check, Copy, KeyRound, Plus, Trash2 } from "lucide-react";
import { useEffect, useId, useRef, useState, type FormEvent, type RefObject } from "react";
import { formatDate, formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, QueryFailure, SettingRow, TextField, useMutationToast } from "../../../shared/ui";
import type { SubsonicApiKeyDTO } from "../api/decoders";
import { useCreateSubsonicApiKey, useRevealSubsonicApiKey, useRevokeSubsonicApiKey, useSubsonicApiKeys } from "../hooks/use-api-keys";
import styles from "./subsonic.module.css";

const MAX_NAME = 64;

const failureMessages = {
  invalid_input: "名称需为 1 到 64 个字符。",
  not_found: "此密钥已吊销，列表已刷新。",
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
  const keys = useSubsonicApiKeys();
  const create = useCreateSubsonicApiKey();
  const reveal = useRevealSubsonicApiKey();
  const revoke = useRevokeSubsonicApiKey();
  useMutationToast(revoke, {
    success: () => `已吊销密钥“${revoke.variables?.name ?? ""}”，使用它的客户端将无法登录`,
    failure: { title: "无法吊销密钥", messages: failureMessages },
  });
  useMutationToast(reveal, { failure: { title: "无法复制", messages: failureMessages } });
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
        label="API 密钥"
        description="支持 API 密钥的客户端只需填写服务器地址和密钥即可登录。建议每个客户端使用单独的密钥，不再使用时将其吊销。"
        plainLabel
      >
        <Button
          variant="icon"
          icon={<Plus size={16} />}
          label="新建 API 密钥"
          onClick={() => {
            create.reset();
            setCreating(true);
          }}
        />
      </SettingRow>
      {keys.isError ? (
        <QueryFailure query={keys} context="read" title="无法加载 API 密钥" />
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
            description={`创建于 ${formatDate(key.created_at)} · ${key.last_used_at === null ? "从未使用" : `上次使用 ${formatDateTime(key.last_used_at)}`}`}
          >
            <span className={styles.keyActions}>
              <Button
                variant="icon"
                icon={copiedId === key.id ? <Check size={16} /> : <Copy size={16} />}
                label={copiedId === key.id ? `已复制密钥 ${key.name}` : `复制密钥 ${key.name}`}
                busy={reveal.isPending && reveal.variables?.id === key.id}
                onClick={() => copy(key)}
              />
              <Button
                variant="icon"
                icon={<Trash2 size={16} />}
                label={`吊销密钥 ${key.name}`}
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
        {shown === null ? null : <SecretView titleId={shownTitleId} title={`密钥“${shown.name}”`} secret={shown.secret} onDone={() => setShown(null)} />}
      </ModalDialog>
      <ConfirmDialog
        open={revoking !== null}
        title={`吊销密钥“${revoking?.name ?? ""}”？`}
        confirmLabel="吊销密钥"
        pending={revoke.isPending}
        onConfirm={() => {
          if (revoking === null) return;
          const done = () => setRevoking(null);
          revoke.mutate({ id: revoking.id, name: revoking.name }, { onSuccess: done, onError: done });
        }}
        onCancel={() => setRevoking(null)}
      >
        <p>使用此密钥的客户端将立即无法登录。吊销后无法恢复，需要时请新建密钥。</p>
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
        <SecretView titleId={titleId} title={`密钥“${created.name}”已创建`} secret={created.secret} onDone={onClose} />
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
      <DialogHeader titleId={titleId} title="新建 API 密钥" headingRef={headingRef} onClose={onCancel} closeDisabled={pending} />
      <DialogBody>
        <TextField
          ref={nameRef}
          label="名称"
          autoComplete="off"
          description="用于区分密钥对应的客户端，例如“手机上的 Symfonium”。"
          value={name}
          error={nameError}
          onChange={(event) => {
            setName(event.target.value);
            setNameError(null);
          }}
        />
        {error === null ? null : <FailureNotice error={error} context="write" messages={failureMessages} title="无法创建密钥" />}
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel} disabled={pending}>
          取消
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? "正在创建…" : "创建"}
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
        <p className={styles.lead}>在客户端的“API 密钥”一栏中填写，用户名和密码留空。之后可以随时在此复制。</p>
        <span className={styles.secretRow}>
          <label htmlFor={fieldId} className={styles.secretLabel}>
            密钥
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
              label={copied ? "已复制密钥" : "复制密钥"}
              onClick={() => {
                void navigator.clipboard.writeText(secret).then(() => setCopied(true));
              }}
            />
          ) : null}
        </span>
      </DialogBody>
      <DialogFooter>
        <Button variant="primary" onClick={onDone}>
          完成
        </Button>
      </DialogFooter>
    </>
  );
}
