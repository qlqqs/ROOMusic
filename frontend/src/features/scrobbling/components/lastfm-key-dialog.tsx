import { type FormEvent, useEffect, useId, useRef, useState } from "react";
import { describeError, failureOf, isOutcomeUncertain } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, ModalDialog, Notice, QueryFailure, Skeleton, TextField, useToast } from "../../../shared/ui";
import type { LastfmKeyDTO } from "../api/decoders";
import { useLastfmKey, useSaveLastfmKey } from "../hooks/use-scrobbling";
import styles from "./scrobbling.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { scrobblingMessages } from "../messages";

const sourceText: Record<LastfmKeyDTO["source"], string> = {
  get bundled() { return messagesFor(scrobblingMessages).sourceBundled; },
  get custom() { return messagesFor(scrobblingMessages).sourceCustom; },
  get missing() { return messagesFor(scrobblingMessages).sourceMissing; },
};

/**
 * 管理员的 Last.fm 应用密钥：显示来源与末四位，填写一对 API key 与 shared secret 替换，或清除自定义密钥的密钥回到内置。
 * 更换或清除后，已连接的成员需要重新连接。保存成功关掉对话框并在顶部提示，失败留在对话框里。
 */
export function LastfmKeyDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const save = useSaveLastfmKey();
  return (
    <ModalDialog open={open} titleId={titleId} initialFocus={headingRef} size="sm" onRequestClose={() => (save.isPending ? undefined : onClose())}>
      <KeyForm titleId={titleId} headingRef={headingRef} save={save} onClose={onClose} />
    </ModalDialog>
  );
}

type FormProps = {
  titleId: string;
  headingRef: React.RefObject<HTMLHeadingElement | null>;
  save: ReturnType<typeof useSaveLastfmKey>;
  onClose: () => void;
};

function KeyForm({ titleId, headingRef, save, onClose }: FormProps) {
  const m = useMessages(scrobblingMessages);
  const { reset } = save;
  useEffect(() => reset(), [reset]);
  const key = useLastfmKey(true);
  const toaster = useToast();
  const [apiKey, setApiKey] = useState("");
  const [sharedSecret, setSharedSecret] = useState("");
  const [errors, setErrors] = useState<{ api?: string | undefined; secret?: string | undefined }>({});
  const [failure, setFailure] = useState<unknown>(null);
  const apiRef = useRef<HTMLInputElement>(null);
  const secretRef = useRef<HTMLInputElement>(null);
  const pending = save.isPending;

  const run = (value: { apiKey: string; sharedSecret: string } | null) => {
    setFailure(null);
    save.mutate(value, {
      onSuccess: (response) => {
        onClose();
        toaster.show({ tone: "success", message: value === null ? m.customKeyCleared(sourceText[response.data.source]) : m.keySaved, key: "scrobbling-lastfm-key" });
      },
      onError: setFailure,
    });
  };

  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    const api = apiKey.trim();
    const secret = sharedSecret.trim();
    const next = { ...(api === "" ? { api: m.apiRequired } : {}), ...(secret === "" ? { secret: m.secretRequired } : {}) };
    setErrors(next);
    if (next.api !== undefined) return apiRef.current?.focus();
    if (next.secret !== undefined) return secretRef.current?.focus();
    run({ apiKey: api, sharedSecret: secret });
  }

  const data = key.data;
  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader titleId={titleId} title={m.keyTitle} headingRef={headingRef} onClose={onClose} closeDisabled={pending} />
      <DialogBody>
        {key.isError ? (
          <QueryFailure query={key} context="read" title={m.keyLoadFailed} />
        ) : data === undefined ? (
          <Skeleton label={m.loadingKey} />
        ) : (
          <p className={styles.lead}>
            {sourceText[data.source]}
            {data.source === "missing" ? null : <span className={styles.lastFour}>API key ···{data.api_key_last_four}</span>}
          </p>
        )}
        <p className={styles.lead}>
          {m.keyHelpBefore}
          <a href="https://www.last.fm/api/account/create" target="_blank" rel="noreferrer">
            {m.createApiAccount}
          </a>
          {m.keyHelpAfter}
        </p>
        <TextField
          ref={apiRef}
          label="API key"
          autoComplete="off"
          spellCheck={false}
          value={apiKey}
          error={errors.api ?? null}
          onChange={(event) => {
            setApiKey(event.target.value);
            setErrors((current) => ({ ...current, api: undefined }));
          }}
        />
        <TextField
          ref={secretRef}
          label="Shared secret"
          type="password"
          autoComplete="off"
          spellCheck={false}
          value={sharedSecret}
          error={errors.secret ?? null}
          onChange={(event) => {
            setSharedSecret(event.target.value);
            setErrors((current) => ({ ...current, secret: undefined }));
          }}
        />
        {failure === null ? null : <SaveFailure error={failure} />}
      </DialogBody>
      <DialogFooter
        status={
          data?.source === "custom" ? (
            <Button onClick={() => run(null)} disabled={pending}>
              {m.clearCustomKey}
            </Button>
          ) : undefined
        }
      >
        <Button onClick={onClose} disabled={pending}>
          {m.cancel}
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? m.saving : m.save}
        </Button>
      </DialogFooter>
    </form>
  );
}

function SaveFailure({ error }: { error: unknown }) {
  const m = useMessages(scrobblingMessages);
  const apiFailure = failureOf(error);
  const uncertain = isOutcomeUncertain(apiFailure);
  const description = describeError(error, { context: "write" });
  return (
    <Notice tone="error" title={uncertain ? m.outcomeUnknown : m.saveFailed} requestId={description.requestId}>
      {uncertain ? m.keyOutcomeUnknown : description.message}
    </Notice>
  );
}
