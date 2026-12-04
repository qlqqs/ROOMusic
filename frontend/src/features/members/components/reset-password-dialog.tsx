import { useId, useRef, useState, type FormEvent, type RefObject } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, ModalDialog, TextField } from "../../../shared/ui";
import { passwordHint, validateNewPassword, type NewPasswordErrors } from "../../auth";
import type { MemberDTO } from "../api/decoders";
import styles from "./reset-password-dialog.module.css";
import { useMessages } from "../../../shared/i18n";
import { memberMessages } from "../messages";

type ResetPasswordDialogProps = {
  /** 要重置密码的成员；null 表示对话框关闭。 */
  member: MemberDTO | null;
  pending: boolean;
  onSubmit: (password: string) => void;
  onCancel: () => void;
};

/**
 * 替成员重置密码：输入新密码两次，本地先按新密码的规则检查。与其他成员对话框一样，命令结束（成功或失败）时由页面关闭，
 * 结果显示在列表上方；提交中 Esc 与“取消”暂时无效。
 */
export function ResetPasswordDialog({ member, pending, onSubmit, onCancel }: ResetPasswordDialogProps) {
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  return (
    <ModalDialog open={member !== null} titleId={titleId} initialFocus={headingRef} size="sm" onRequestClose={() => (pending ? undefined : onCancel())}>
      {member === null ? null : (
        <ResetPasswordForm titleId={titleId} headingRef={headingRef} member={member} pending={pending} onSubmit={onSubmit} onCancel={onCancel} />
      )}
    </ModalDialog>
  );
}

function ResetPasswordForm({
  titleId,
  headingRef,
  member,
  pending,
  onSubmit,
  onCancel,
}: Omit<ResetPasswordDialogProps, "member"> & { member: MemberDTO; titleId: string; headingRef: RefObject<HTMLHeadingElement | null> }) {
  const m = useMessages(memberMessages);
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [errors, setErrors] = useState<NewPasswordErrors>({});
  const passwordRef = useRef<HTMLInputElement>(null);
  const confirmationRef = useRef<HTMLInputElement>(null);

  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    const next = validateNewPassword(password, confirmation);
    setErrors(next);
    if (next.password !== undefined) return passwordRef.current?.focus();
    if (next.confirmation !== undefined) return confirmationRef.current?.focus();
    onSubmit(password);
  }

  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader titleId={titleId} title={m.resetTitle(member.username)} headingRef={headingRef} onClose={onCancel} closeDisabled={pending} />
      <DialogBody>
        <p className={styles.body}>{member.disabled ? m.resetBodyDisabled : m.resetBody}</p>
        <div className={styles.fields}>
          <TextField
            ref={passwordRef}
            label={m.newPassword}
            type="password"
            autoComplete="new-password"
            description={passwordHint()}
            value={password}
            error={errors.password ?? null}
            onChange={(event) => {
              setPassword(event.target.value);
              setErrors({});
            }}
          />
          <TextField
            ref={confirmationRef}
            label={m.confirmNewPassword}
            type="password"
            autoComplete="new-password"
            value={confirmation}
            error={errors.confirmation ?? null}
            onChange={(event) => {
              setConfirmation(event.target.value);
              setErrors({});
            }}
          />
        </div>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel} disabled={pending}>
          {m.cancel}
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? m.resetting : m.resetPassword}
        </Button>
      </DialogFooter>
    </form>
  );
}
