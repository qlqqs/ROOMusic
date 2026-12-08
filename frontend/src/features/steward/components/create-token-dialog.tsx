import { type FormEvent, type RefObject, useId, useRef, useState } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, OptionCard, Segmented, type SegmentedOption, TextField } from "../../../shared/ui";
import type { CreatedTokenDTO, TokenScope } from "../api/decoders";
import type { NewToken } from "../api/endpoints";
import { CreatedToken } from "./created-token";
import styles from "./token-dialog.module.css";
import { scopeLabels, tokenFailureMessages } from "./token-messages";
import { ScopeIcon } from "./token-scope";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type CreateTokenDialogProps = {
  open: boolean;
  /** 管理员才能签发“仅上传”令牌。 */
  admin: boolean;
  pending: boolean;
  /** 上一次签发的错误；没有时是 null。 */
  error: unknown;
  /** 刚签发的令牌（含明文）；有它时对话框显示明文而不是表单。 */
  created: CreatedTokenDTO | null;
  onSubmit: (input: NewToken) => void;
  /** 关闭对话框；调用方同时丢弃明文和错误。 */
  onClose: () => void;
};

const memberScopes: readonly TokenScope[] = ["read", "read_write"];
const adminScopes: readonly TokenScope[] = [...memberScopes, "upload"];

/** 有效期按天数选；0 表示不过期。 */
const lifetimeOptions: readonly SegmentedOption<number>[] = [
  { value: 30, get label() { return messagesFor(stewardMessages).days30; } },
  { value: 90, get label() { return messagesFor(stewardMessages).days90; } },
  { value: 365, get label() { return messagesFor(stewardMessages).year1; } },
  { value: 0, get label() { return messagesFor(stewardMessages).noExpiry; } },
];

const DAY = 24 * 60 * 60 * 1000;
const MAX_NAME = 64;

/**
 * 新建令牌的对话框：先填名称、权限与有效期；签发成功后同一个对话框改为显示明文和接入命令，明文只显示这一次。
 * 提交中 Esc 与“取消”暂时无效；显示明文时只能点“完成”关闭，避免误按 Esc 丢掉还没复制的令牌。
 */
export function CreateTokenDialog({ open, admin, pending, error, created, onSubmit, onClose }: CreateTokenDialogProps) {
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  return (
    <ModalDialog
      open={open}
      titleId={titleId}
      initialFocus={headingRef}
      size="md"
      onRequestClose={() => {
        if (!pending && created === null) onClose();
      }}
    >
      {created === null ? (
        <CreateTokenForm admin={admin} titleId={titleId} headingRef={headingRef} pending={pending} error={error} onSubmit={onSubmit} onCancel={onClose} />
      ) : (
        <CreatedToken titleId={titleId} token={created} onDone={onClose} />
      )}
    </ModalDialog>
  );
}

type CreateTokenFormProps = {
  admin: boolean;
  titleId: string;
  headingRef: RefObject<HTMLHeadingElement | null>;
  pending: boolean;
  error: unknown;
  onSubmit: (input: NewToken) => void;
  onCancel: () => void;
};

function CreateTokenForm({ admin, titleId, headingRef, pending, error, onSubmit, onCancel }: CreateTokenFormProps) {
  const m = useMessages(stewardMessages);
  const [name, setName] = useState("");
  const [scope, setScope] = useState<TokenScope>("read");
  const [days, setDays] = useState(90);
  const [nameError, setNameError] = useState<string | null>(null);
  const nameRef = useRef<HTMLInputElement>(null);
  const scopeName = useId();
  const lifetimeLabelId = useId();
  const scopeHints: Record<TokenScope, string> = { read: m.scopeRead, read_write: m.scopeWrite, upload: m.scopeUpload };

  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    const trimmed = name.trim();
    if (trimmed === "" || [...trimmed].length > MAX_NAME) {
      setNameError(tokenFailureMessages.invalid_input);
      nameRef.current?.focus();
      return;
    }
    onSubmit({ name: trimmed, scope, expires_at: days === 0 ? null : new Date(Date.now() + days * DAY).toISOString() });
  }

  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader titleId={titleId} title={m.newAccessToken} headingRef={headingRef} onClose={onCancel} closeDisabled={pending} />
      <DialogBody>
        <div className={styles.fields}>
          <TextField
            ref={nameRef}
            label={m.tokenName}
            autoComplete="off"
            description={m.tokenNameHint}
            value={name}
            error={nameError}
            onChange={(event) => {
              setName(event.target.value);
              setNameError(null);
            }}
          />
          <fieldset className={styles.scopes}>
            <legend className={styles.choiceLabel}>{m.scope}</legend>
            {(admin ? adminScopes : memberScopes).map((value) => (
              <OptionCard
                key={value}
                type="radio"
                name={scopeName}
                value={value}
                checked={scope === value}
                disabled={pending}
                onChange={(checked) => {
                  if (checked) setScope(value);
                }}
                title={
                  <span className={styles.scopeTitle}>
                    <ScopeIcon scope={value} />
                    {scopeLabels[value]}
                  </span>
                }
                description={scopeHints[value]}
              />
            ))}
          </fieldset>
          <div className={styles.choice}>
            <span id={lifetimeLabelId} className={styles.choiceLabel}>
              {m.expiry}
            </span>
            <Segmented options={lifetimeOptions} value={days} onChange={setDays} disabled={pending} labelId={lifetimeLabelId} />
          </div>
        </div>
        {error === null ? null : <FailureNotice error={error} context="write" messages={tokenFailureMessages} title={m.createTokenFailed} />}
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
