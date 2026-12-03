import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { describeFailure, failureOf, isOutcomeUncertain } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, ModalDialog, Notice, QueryFailure, Skeleton, TextField, useToast } from "../../../shared/ui";
import type { LastfmKeyDTO } from "../api/decoders";
import { useLastfmKey, useSaveLastfmKey } from "../hooks/use-scrobbling";
import styles from "./scrobbling.module.css";

const sourceText: Record<LastfmKeyDTO["source"], string> = {
  bundled: "正在使用 ROOMusic 内置密钥。",
  custom: "正在使用自定义密钥。",
  missing: "还没有密钥，成员暂时无法连接 Last.fm。",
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
        toaster.show({ tone: "success", message: value === null ? `已清除自定义密钥。${sourceText[response.data.source]}` : "已保存 Last.fm 应用密钥", key: "scrobbling-lastfm-key" });
      },
      onError: setFailure,
    });
  };

  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    const api = apiKey.trim();
    const secret = sharedSecret.trim();
    const next = { ...(api === "" ? { api: "请填写 API key。" } : {}), ...(secret === "" ? { secret: "请填写 shared secret。" } : {}) };
    setErrors(next);
    if (next.api !== undefined) return apiRef.current?.focus();
    if (next.secret !== undefined) return secretRef.current?.focus();
    run({ apiKey: api, sharedSecret: secret });
  }

  const data = key.data;
  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader titleId={titleId} title="Last.fm 应用密钥" headingRef={headingRef} onClose={onClose} closeDisabled={pending} />
      <DialogBody>
        {key.isError ? (
          <QueryFailure query={key} context="read" title="无法加载密钥状态" />
        ) : data === undefined ? (
          <Skeleton label="正在加载密钥状态…" />
        ) : (
          <p className={styles.lead}>
            {sourceText[data.source]}
            {data.source === "missing" ? null : <span className={styles.lastFour}>API key ···{data.api_key_last_four}</span>}
          </p>
        )}
        <p className={styles.lead}>
          在 Last.fm 上
          <a href="https://www.last.fm/api/account/create" target="_blank" rel="noreferrer">
            创建 API 账号
          </a>
          后获取。更换或清除后，已连接的成员需要重新连接。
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
              清除自定义密钥
            </Button>
          ) : undefined
        }
      >
        <Button onClick={onClose} disabled={pending}>
          取消
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? "正在保存…" : "保存"}
        </Button>
      </DialogFooter>
    </form>
  );
}

function SaveFailure({ error }: { error: unknown }) {
  const apiFailure = failureOf(error);
  const uncertain = isOutcomeUncertain(apiFailure);
  const description = apiFailure === null ? { message: "发生未知错误，请刷新页面后重试。", requestId: null } : describeFailure(apiFailure, { context: "write" });
  return (
    <Notice tone="error" title={uncertain ? "无法确认结果" : "无法保存"} requestId={description.requestId}>
      {uncertain ? "无法确认是否已保存。请关闭后重新打开，查看密钥状态。" : description.message}
    </Notice>
  );
}
