import { type FormEvent, useEffect, useId, useRef, useState } from "react";
import { describeError, failureOf, isHttpFailure, isOutcomeUncertain } from "../../../shared/api";
import { Server } from "lucide-react";
import { Button, DialogBody, DialogFooter, DialogHeader, ModalDialog, Notice, TextField } from "../../../shared/ui";
import { useConnectListenBrainz } from "../hooks/use-scrobbling";
import styles from "./scrobbling.module.css";
import { useMessages } from "../../../shared/i18n";
import { scrobblingMessages } from "../messages";

export const officialListenBrainz = "https://api.listenbrainz.org";

type Props = {
  open: boolean;
  /** 已保存的服务地址（重新连接时沿用）；没有时是官方地址。 */
  baseURL: string | null;
  /** 连接成功时给对方用户名，取消时给 null。 */
  onClose: (username: string | null) => void;
};

/** 连接 ListenBrainz：填用户令牌，自建服务可以展开改地址。服务器先校验令牌，错误留在对话框里。 */
export function ListenBrainzDialog({ open, baseURL, onClose }: Props) {
  const titleId = useId();
  const tokenRef = useRef<HTMLInputElement>(null);
  const mutation = useConnectListenBrainz();
  return (
    <ModalDialog open={open} titleId={titleId} initialFocus={tokenRef} size="sm" onRequestClose={() => (mutation.isPending ? undefined : onClose(null))}>
      <ConnectForm titleId={titleId} tokenRef={tokenRef} savedBaseURL={baseURL} mutation={mutation} onClose={onClose} />
    </ModalDialog>
  );
}

type FormProps = {
  titleId: string;
  tokenRef: React.RefObject<HTMLInputElement | null>;
  savedBaseURL: string | null;
  mutation: ReturnType<typeof useConnectListenBrainz>;
  onClose: (username: string | null) => void;
};

/** 内容只在打开时挂载：每次打开都从空令牌开始。 */
function ConnectForm({ titleId, tokenRef, savedBaseURL, mutation, onClose }: FormProps) {
  const m = useMessages(scrobblingMessages);
  const { reset } = mutation;
  useEffect(() => reset(), [reset]);
  const custom = savedBaseURL !== null && savedBaseURL !== officialListenBrainz ? savedBaseURL : "";
  const [token, setToken] = useState("");
  const [address, setAddress] = useState(custom);
  const [tokenError, setTokenError] = useState<string | null>(null);
  const [addressError, setAddressError] = useState<string | null>(null);
  const [failure, setFailure] = useState<unknown>(null);
  // 自建服务的地址框：用过自建地址时直接展开；地址出错时也展开，错误才看得见。
  const [showAddress, setShowAddress] = useState(custom !== "");
  const addressRef = useRef<HTMLInputElement>(null);
  const revealed = useRef(showAddress);
  // 点“自建服务”或地址出错而展开时，焦点移到地址框（按钮已经卸载）。
  useEffect(() => {
    if (showAddress && !revealed.current) addressRef.current?.focus();
    revealed.current = showAddress;
  }, [showAddress]);
  const pending = mutation.isPending;

  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    const value = token.trim();
    if (value === "") {
      setTokenError(m.tokenRequired);
      tokenRef.current?.focus();
      return;
    }
    const base = address.trim();
    setFailure(null);
    mutation.mutate(
      { token: value, baseURL: base === "" ? null : base },
      {
        onSuccess: (response) => onClose(response.data.listenbrainz.remote_username ?? ""),
        onError: (error) => {
          const apiFailure = failureOf(error);
          if (isHttpFailure(apiFailure, 400, "invalid_credential")) {
            setTokenError(m.tokenInvalid);
            tokenRef.current?.focus();
          } else if (isHttpFailure(apiFailure, 403, "address_not_allowed")) {
            setShowAddress(true);
            setAddressError(m.addressNotAllowed);
            addressRef.current?.focus();
          } else if (isHttpFailure(apiFailure, 400, "invalid_input") && base !== "") {
            setShowAddress(true);
            setAddressError(m.addressInvalid);
            addressRef.current?.focus();
          } else {
            setFailure(error);
          }
        },
      },
    );
  }

  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader titleId={titleId} title={m.connectListenBrainz} onClose={() => onClose(null)} closeDisabled={pending} />
      <DialogBody>
        <p className={styles.lead}>
          {m.tokenHelpBefore}
          <a href="https://listenbrainz.org/settings/" target="_blank" rel="noreferrer">
            {m.settingsPage}
          </a>
          {m.tokenHelpAfter}
        </p>
        <TextField
          ref={tokenRef}
          label={m.userToken}
          type="password"
          autoComplete="off"
          spellCheck={false}
          value={token}
          error={tokenError}
          onChange={(event) => {
            setToken(event.target.value);
            setTokenError(null);
          }}
        />
        {showAddress ? (
          <TextField
            ref={addressRef}
            label={m.serviceAddress}
            type="url"
            inputMode="url"
            spellCheck={false}
            placeholder={officialListenBrainz}
            description={m.serviceAddressDescription}
            value={address}
            error={addressError}
            onChange={(event) => {
              setAddress(event.target.value);
              setAddressError(null);
            }}
          />
        ) : (
          <span>
            <Button icon={<Server size={16} />} onClick={() => setShowAddress(true)}>
              {m.selfHosted}
            </Button>
          </span>
        )}
        {failure === null ? null : <ConnectFailure error={failure} />}
      </DialogBody>
      <DialogFooter>
        <Button onClick={() => onClose(null)} disabled={pending}>
          {m.cancel}
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? m.verifying : m.connect}
        </Button>
      </DialogFooter>
    </form>
  );
}

function ConnectFailure({ error }: { error: unknown }) {
  const m = useMessages(scrobblingMessages);
  const apiFailure = failureOf(error);
  const uncertain = isOutcomeUncertain(apiFailure);
  const description = describeError(error, { context: "write" });
  return (
    <Notice tone="error" title={uncertain ? m.outcomeUnknown : m.connectFailed} requestId={description.requestId}>
      {uncertain ? m.lbOutcomeUnknown : description.message}
    </Notice>
  );
}
