import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { describeFailure, failureOf, isHttpFailure, isOutcomeUncertain } from "../../../shared/api";
import { Server } from "lucide-react";
import { Button, DialogBody, DialogFooter, DialogHeader, ModalDialog, Notice, TextField } from "../../../shared/ui";
import { useConnectListenBrainz } from "../hooks/use-scrobbling";
import styles from "./scrobbling.module.css";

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
      setTokenError("请填写用户令牌。");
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
            setTokenError("令牌无效。");
            tokenRef.current?.focus();
          } else if (isHttpFailure(apiFailure, 403, "address_not_allowed")) {
            setShowAddress(true);
            setAddressError("此地址未被允许访问，请管理员将其加入出站允许列表。");
            addressRef.current?.focus();
          } else if (isHttpFailure(apiFailure, 400, "invalid_input") && base !== "") {
            setShowAddress(true);
            setAddressError("地址格式无效，应以 http:// 或 https:// 开头。");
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
      <DialogHeader titleId={titleId} title="连接 ListenBrainz" onClose={() => onClose(null)} closeDisabled={pending} />
      <DialogBody>
        <p className={styles.lead}>
          在 ListenBrainz 的
          <a href="https://listenbrainz.org/settings/" target="_blank" rel="noreferrer">
            设置页
          </a>
          复制用户令牌。令牌将加密保存，仅用于提交你的听歌记录。
        </p>
        <TextField
          ref={tokenRef}
          label="用户令牌"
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
            label="服务地址"
            type="url"
            inputMode="url"
            spellCheck={false}
            placeholder={officialListenBrainz}
            description="兼容 ListenBrainz 接口的自建服务；留空则使用官方地址。"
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
              自建服务
            </Button>
          </span>
        )}
        {failure === null ? null : <ConnectFailure error={failure} />}
      </DialogBody>
      <DialogFooter>
        <Button onClick={() => onClose(null)} disabled={pending}>
          取消
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? "正在校验…" : "连接"}
        </Button>
      </DialogFooter>
    </form>
  );
}

function ConnectFailure({ error }: { error: unknown }) {
  const apiFailure = failureOf(error);
  const uncertain = isOutcomeUncertain(apiFailure);
  const description = apiFailure === null ? { message: "发生未知错误，请刷新页面后重试。", requestId: null } : describeFailure(apiFailure, { context: "write" });
  return (
    <Notice tone="error" title={uncertain ? "无法确认结果" : "无法连接"} requestId={description.requestId}>
      {uncertain ? "无法确认是否已保存。请关闭对话框，查看 ListenBrainz 一行的状态。" : description.message}
    </Notice>
  );
}
