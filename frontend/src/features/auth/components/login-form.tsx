import { useRef, useState, type FormEvent } from "react";
import { FailureNotice, Notice, TextField, Button } from "../../../shared/ui";
import type { SessionNotice } from "../session/session-controller";
import { useLogin } from "../hooks/use-session-actions";
import styles from "./auth-form.module.css";
import { useMessages } from "../../../shared/i18n";
import { authMessages } from "../messages";

function noticeText(notice: SessionNotice, m: (typeof authMessages)["en"]): string {
  switch (notice) {
    case "signed_out":
      return m.signedOut;
    case "expired":
      return m.expired;
    case "setup_complete":
      return m.setupComplete;
    case "setup_closed":
      return m.setupClosed;
  }
}

type FieldErrors = { username?: string; password?: string };

type LoginFormProps = {
  /** 为什么回到了登录页：退出、失效、初始化后自动登录失败。 */
  notice: SessionNotice | null;
  initialUsername: string | null;
};

export function LoginForm({ notice, initialUsername }: LoginFormProps) {
  const m = useMessages(authMessages);
  const [username, setUsername] = useState(initialUsername ?? "");
  const [password, setPassword] = useState("");
  const [errors, setErrors] = useState<FieldErrors>({});
  const usernameRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const login = useLogin();

  function submit(event: FormEvent) {
    event.preventDefault();
    const next: FieldErrors = {};
    if (username.trim() === "") next.username = m.usernameRequired;
    if (password === "") next.password = m.passwordRequired;
    setErrors(next);
    if (next.username !== undefined) return usernameRef.current?.focus();
    if (next.password !== undefined) return passwordRef.current?.focus();
    login.mutate({ username: username.trim(), password });
  }

  return (
    <form className={styles.form} onSubmit={submit} noValidate aria-label={m.signIn}>
      {notice === null ? null : <Notice>{noticeText(notice, m)}</Notice>}
      {login.isError ? (
        <FailureNotice error={login.error} messages={{ invalid_credentials: m.invalidCredentials, too_many_attempts: m.loginThrottled }} />
      ) : null}
      <div className={styles.fields}>
        <TextField
          ref={usernameRef}
          label={m.username}
          autoComplete="username"
          value={username}
          error={errors.username ?? null}
          onChange={(event) => setUsername(event.target.value)}
        />
        <TextField
          ref={passwordRef}
          label={m.password}
          type="password"
          autoComplete="current-password"
          value={password}
          error={errors.password ?? null}
          onChange={(event) => setPassword(event.target.value)}
        />
      </div>
      <div className={styles.actions}>
        <Button type="submit" variant="primary" busy={login.isPending}>
          {login.isPending ? m.signingIn : m.signIn}
        </Button>
      </div>
    </form>
  );
}
