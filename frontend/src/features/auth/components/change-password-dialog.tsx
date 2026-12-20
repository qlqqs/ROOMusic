import { KeyRound } from "lucide-react";
import { useEffect, useId, useRef, useState, type FormEvent, type RefObject } from "react";
import { describeError, failureOf, isHttpFailure, isOutcomeUncertain } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, ModalDialog, Notice, TextField } from "../../../shared/ui";
import { newPasswordRuleMessage, passwordHint, validatePasswordChange, type PasswordChangeErrors } from "../account-rules";
import { usePasswordChange, type PasswordChangeMutation } from "../hooks/use-password-change";
import { useViewerScope } from "../session/session-context";
import styles from "./change-password-dialog.module.css";
import { useMessages } from "../../../shared/i18n";
import { authMessages } from "../messages";

/**
 * 设置 › 账号里的“修改密码”：按钮与对话框。成功的结果显示在对话框里，当前页面不掉线。
 * 改密会作废这个账号的 Subsonic 密钥与管家访问令牌：onChanged 由页面给出，重读那些列表（auth 不认识它们）。
 */
export function ChangePasswordButton({ onChanged }: { onChanged?: () => void }) {
  const m = useMessages(authMessages);
  const { viewer } = useViewerScope();
  const mutation = usePasswordChange();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button
        icon={<KeyRound size={16} />}
        onClick={() => {
          mutation.reset();
          setOpen(true);
        }}
      >
        {m.changePassword}
      </Button>
      <ChangePasswordDialog
        open={open}
        username={viewer.username}
        requiresCurrent={viewer.role !== "admin"}
        mutation={mutation}
        onChanged={onChanged}
        onClose={() => setOpen(false)}
      />
    </>
  );
}

type ChangePasswordDialogProps = {
  open: boolean;
  /** 当前账号的用户名：放进隐藏的 username 字段，让密码管理器把新密码记到这个账号下。 */
  username: string;
  /** 管理员改自己的密码不需要当前密码，不显示这个字段。 */
  requiresCurrent: boolean;
  mutation: PasswordChangeMutation;
  onChanged?: (() => void) | undefined;
  onClose: () => void;
};

/**
 * 修改密码的对话框：提交中 Esc 与“取消”暂时无效；当前密码不对、新密码不合规显示在字段旁，其余失败留在对话框里。
 * 成功后对话框不关，表单换成结果和“完成”，点“完成”或按 Esc 关闭。
 */
export function ChangePasswordDialog({ open, username, requiresCurrent, mutation, onChanged, onClose }: ChangePasswordDialogProps) {
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  return (
    <ModalDialog open={open} titleId={titleId} initialFocus={headingRef} size="sm" onRequestClose={() => (mutation.pending ? undefined : onClose())}>
      <ChangePasswordContent
        titleId={titleId}
        headingRef={headingRef}
        username={username}
        requiresCurrent={requiresCurrent}
        mutation={mutation}
        onChanged={onChanged}
        onClose={onClose}
      />
    </ModalDialog>
  );
}

type ContentProps = Omit<ChangePasswordDialogProps, "open"> & { titleId: string; headingRef: RefObject<HTMLHeadingElement | null> };

/** 对话框的内容只在打开时挂载：每次打开都从表单开始。 */
function ChangePasswordContent(props: ContentProps) {
  const [changed, setChanged] = useState(false);
  return changed ? (
    <PasswordChanged {...props} />
  ) : (
    <ChangePasswordForm
      {...props}
      onSucceeded={() => {
        setChanged(true);
        props.onChanged?.();
      }}
    />
  );
}

/**
 * 成功的结果。提交按钮随表单一起卸载，焦点会丢，所以移到“完成”上（唯一的操作，回车即关闭）；
 * 结果文字经 aria-describedby 关联到“完成”，读屏在焦点到达时一起读出。
 */
function PasswordChanged({ titleId, headingRef, onClose }: ContentProps) {
  const m = useMessages(authMessages);
  const resultId = useId();
  const doneRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    doneRef.current?.focus();
  }, []);
  return (
    <>
      <DialogHeader titleId={titleId} title={m.changePassword} headingRef={headingRef} />
      <DialogBody>
        <p id={resultId} className={styles.lead}>
          {m.passwordChanged}
        </p>
      </DialogBody>
      <DialogFooter>
        <Button ref={doneRef} variant="primary" aria-describedby={resultId} onClick={onClose}>
          {m.done}
        </Button>
      </DialogFooter>
    </>
  );
}

type Failure = { error: unknown; uncertain: boolean };

function ChangePasswordForm({
  titleId,
  headingRef,
  username,
  requiresCurrent,
  mutation,
  onClose,
  onSucceeded,
}: ContentProps & { onSucceeded: () => void }) {
  const m = useMessages(authMessages);
  const [current, setCurrent] = useState("");
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [errors, setErrors] = useState<PasswordChangeErrors>({});
  const [failure, setFailure] = useState<Failure | null>(null);
  const currentRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const confirmationRef = useRef<HTMLInputElement>(null);
  const { pending } = mutation;

  const edited = (set: (value: string) => void) => (event: { target: { value: string } }) => {
    set(event.target.value);
    setErrors({});
  };

  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    const currentPassword = requiresCurrent ? current : null;
    const next = validatePasswordChange({ current: currentPassword, password, confirmation });
    setErrors(next);
    if (next.current !== undefined) return currentRef.current?.focus();
    if (next.password !== undefined) return passwordRef.current?.focus();
    if (next.confirmation !== undefined) return confirmationRef.current?.focus();
    setFailure(null);
    mutation.submit(
      { currentPassword, newPassword: password },
      {
        onSucceeded,
        onFailed: (error) => {
          const apiFailure = failureOf(error);
          if (isHttpFailure(apiFailure, 403, "current_password_incorrect")) {
            setErrors({ current: m.currentPasswordWrong });
            currentRef.current?.focus();
            return;
          }
          if (isHttpFailure(apiFailure, 400, "invalid_input")) {
            setErrors({ password: newPasswordRuleMessage() });
            passwordRef.current?.focus();
            return;
          }
          setFailure({ error, uncertain: isOutcomeUncertain(apiFailure) });
        },
      },
    );
  }

  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader titleId={titleId} title={m.changePassword} headingRef={headingRef} onClose={onClose} closeDisabled={pending} />
      <DialogBody>
        <p className={styles.lead}>{m.otherDevicesSignOut}</p>
        <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
        <div className={styles.fields}>
          {requiresCurrent ? (
            <TextField
              ref={currentRef}
              label={m.currentPassword}
              type="password"
              autoComplete="current-password"
              value={current}
              error={errors.current ?? null}
              onChange={edited(setCurrent)}
            />
          ) : null}
          <TextField
            ref={passwordRef}
            label={m.newPassword}
            type="password"
            autoComplete="new-password"
            description={passwordHint()}
            value={password}
            error={errors.password ?? null}
            onChange={edited(setPassword)}
          />
          <TextField
            ref={confirmationRef}
            label={m.confirmNewPassword}
            type="password"
            autoComplete="new-password"
            value={confirmation}
            error={errors.confirmation ?? null}
            onChange={edited(setConfirmation)}
          />
        </div>
        {failure === null ? null : <PasswordChangeFailure failure={failure} />}
      </DialogBody>
      <DialogFooter>
        <Button onClick={onClose} disabled={pending}>
          {m.cancel}
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? m.changingPassword : m.changePassword}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** 字段以外的失败：结果不确定时告诉用户怎么核对（不自动重试），其余按错误码选文案。 */
function PasswordChangeFailure({ failure }: { failure: Failure }) {
  const m = useMessages(authMessages);
  // 当前密码输错太多次被限速：不是这个字段填错了，放在对话框的失败提示里，不放字段旁。
  const description = describeError(failure.error, { context: "write", messages: { too_many_attempts: m.changeThrottled } });
  return (
    <Notice tone="error" title={failure.uncertain ? m.outcomeUnknownTitle : m.changeFailedTitle} requestId={description.requestId}>
      {failure.uncertain ? m.changeOutcomeUnknown : description.message}
    </Notice>
  );
}
