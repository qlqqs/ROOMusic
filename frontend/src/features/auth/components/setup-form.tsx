import { useRef, useState, type FormEvent } from "react";
import { Button, FailureNotice, TextField } from "../../../shared/ui";
import { invalidAccountMessage, passwordHint, validateNewAccount, type NewAccountErrors } from "../account-rules";
import { useSetupAdmin } from "../hooks/use-session-actions";
import styles from "./auth-form.module.css";
import { useMessages } from "../../../shared/i18n";
import { authMessages } from "../messages";

export function SetupForm() {
  const m = useMessages(authMessages);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [errors, setErrors] = useState<NewAccountErrors>({});
  const usernameRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const confirmationRef = useRef<HTMLInputElement>(null);
  const setup = useSetupAdmin();

  function submit(event: FormEvent) {
    event.preventDefault();
    const next = validateNewAccount({ username, password, confirmation });
    setErrors(next);
    if (next.username !== undefined) return usernameRef.current?.focus();
    if (next.password !== undefined) return passwordRef.current?.focus();
    if (next.confirmation !== undefined) return confirmationRef.current?.focus();
    setup.mutate({ username: username.trim(), password });
  }

  return (
    <form className={styles.form} onSubmit={submit} noValidate aria-label={m.createAdmin}>
      {setup.isError ? (
        <FailureNotice
          error={setup.error}
          context="write"
          messages={{
            invalid_input: invalidAccountMessage(),
            setup_closed: m.setupClosed,
          }}
        />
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
          autoComplete="new-password"
          description={passwordHint()}
          value={password}
          error={errors.password ?? null}
          onChange={(event) => setPassword(event.target.value)}
        />
        <TextField
          ref={confirmationRef}
          label={m.confirmPassword}
          type="password"
          autoComplete="new-password"
          value={confirmation}
          error={errors.confirmation ?? null}
          onChange={(event) => setConfirmation(event.target.value)}
        />
      </div>
      <div className={styles.actions}>
        <Button type="submit" variant="primary" busy={setup.isPending}>
          {setup.isPending ? m.creating : m.createAdminAndSignIn}
        </Button>
      </div>
    </form>
  );
}
