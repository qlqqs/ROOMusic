import { type FormEvent, type RefObject, useEffect, useId, useRef, useState } from "react";
import { describeError, failureOf, isHttpFailure, isOutcomeUncertain } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, ModalDialog, Notice, TextField } from "../../../shared/ui";
import { useConfirmSubsonicPassword } from "../hooks/use-subsonic";
import styles from "./subsonic.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { subsonicMessages } from "../messages";

type ConfirmPasswordDialogProps = {
  open: boolean;
  /** 放进隐藏的 username 字段，让密码管理器填对账号。 */
  username: string;
  /** confirmed：这次打开里确认成功过。 */
  onClose: (confirmed: boolean) => void;
};

/** 确认登录密码：提交中 Esc 与“取消”暂时无效；成功后对话框不关，换成结果与“完成”。 */
export function ConfirmPasswordDialog({ open, username, onClose }: ConfirmPasswordDialogProps) {
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const mutation = useConfirmSubsonicPassword();
  return (
    <ModalDialog
      open={open}
      titleId={titleId}
      initialFocus={headingRef}
      size="sm"
      onRequestClose={() => (mutation.isPending ? undefined : onClose(mutation.isSuccess))}
    >
      <DialogContent titleId={titleId} headingRef={headingRef} username={username} mutation={mutation} onClose={onClose} />
    </ModalDialog>
  );
}

type ContentProps = {
  titleId: string;
  headingRef: RefObject<HTMLHeadingElement | null>;
  username: string;
  mutation: ReturnType<typeof useConfirmSubsonicPassword>;
  onClose: (confirmed: boolean) => void;
};

/** 内容只在打开时挂载：每次打开都从空表单开始。 */
function DialogContent(props: ContentProps) {
  // 上次打开留下的成功或失败不带进这一次。
  const { reset } = props.mutation;
  useEffect(() => reset(), [reset]);
  const [confirmed, setConfirmed] = useState(false);
  return confirmed ? <Confirmed {...props} /> : <ConfirmForm {...props} onConfirmed={() => setConfirmed(true)} />;
}

/** 成功：表单卸载后焦点移到“完成”上，结果文字经 aria-describedby 一起读出。 */
function Confirmed({ titleId, headingRef, onClose }: ContentProps) {
  const m = useMessages(subsonicMessages);
  const resultId = useId();
  const doneRef = useRef<HTMLButtonElement>(null);
  useEffect(() => doneRef.current?.focus(), []);
  return (
    <>
      <DialogHeader titleId={titleId} title={m.confirmLoginPassword} headingRef={headingRef} />
      <DialogBody>
        <p id={resultId} className={styles.lead}>
          {m.confirmed}
        </p>
      </DialogBody>
      <DialogFooter>
        <Button ref={doneRef} variant="primary" aria-describedby={resultId} onClick={() => onClose(true)}>
          {m.done}
        </Button>
      </DialogFooter>
    </>
  );
}

const failureText = {
  get too_many_attempts() { return messagesFor(subsonicMessages).tooManyAttempts; },
  get subsonic_disabled() { return messagesFor(subsonicMessages).subsonicDisabled; },
};

function ConfirmForm({ titleId, headingRef, username, mutation, onClose, onConfirmed }: ContentProps & { onConfirmed: () => void }) {
  const m = useMessages(subsonicMessages);
  const [password, setPassword] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [failure, setFailure] = useState<unknown>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const pending = mutation.isPending;

  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    if (password === "") {
      setFieldError(m.passwordRequired);
      passwordRef.current?.focus();
      return;
    }
    setFailure(null);
    mutation.mutate(password, {
      onSuccess: onConfirmed,
      onError: (error) => {
        if (isHttpFailure(failureOf(error), 403, "current_password_incorrect")) {
          setFieldError(m.passwordWrong);
          passwordRef.current?.focus();
          return;
        }
        setFailure(error);
      },
    });
  }

  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader titleId={titleId} title={m.confirmLoginPassword} headingRef={headingRef} onClose={() => onClose(false)} closeDisabled={pending} />
      <DialogBody>
        <p className={styles.lead}>{m.confirmLead}</p>
        <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
        <TextField
          ref={passwordRef}
          label={m.loginPassword}
          type="password"
          autoComplete="current-password"
          value={password}
          error={fieldError}
          onChange={(event) => {
            setPassword(event.target.value);
            setFieldError(null);
          }}
        />
        {failure === null ? null : <ConfirmFailure error={failure} />}
      </DialogBody>
      <DialogFooter>
        <Button onClick={() => onClose(false)} disabled={pending}>
          {m.cancel}
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? m.confirming : m.confirm}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** 字段以外的失败：结果不确定时让用户刷新后看状态，不自动重试。 */
function ConfirmFailure({ error }: { error: unknown }) {
  const m = useMessages(subsonicMessages);
  const apiFailure = failureOf(error);
  const uncertain = isOutcomeUncertain(apiFailure);
  const description = describeError(error, { context: "write", messages: failureText });
  return (
    <Notice tone="error" title={uncertain ? m.outcomeUnknown : m.confirmFailed} requestId={description.requestId}>
      {uncertain ? m.confirmOutcomeUnknown : description.message}
    </Notice>
  );
}
