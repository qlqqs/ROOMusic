import { useLocation, useNavigate } from "@tanstack/react-router";
import { Check, Globe, KeyRound, Link2, Lock, RefreshCw, Unplug } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { formatDateTime, formatRelativeTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, FailureNotice, SettingRow, SettingsGroup, StatusTag, failureToast, useToast } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import type { ScrobbleAccountDTO } from "../api/decoders";
import type { ScrobbleService } from "../api/endpoints";
import { useAuthorizeLastfm, useCompleteLastfm, useDisconnectScrobbling, useScrobblingStatus, useSetPlaylistsPublic } from "../hooks/use-scrobbling";
import { LastfmKeyDialog } from "./lastfm-key-dialog";
import { ListenBrainzDialog } from "./listenbrainz-dialog";
import styles from "./scrobbling.module.css";

export const serviceNames: Record<ScrobbleService, string> = { lastfm: "Last.fm", listenbrainz: "ListenBrainz" };

const failureMessages = {
  invalid_state: "授权已过期，请重新连接。",
  invalid_credential: "对方没有通过授权，请重新连接。",
  lastfm_unavailable: "管理员尚未配置 Last.fm 应用密钥。",
  address_not_allowed: "实例没有放行这个服务地址。",
};

/** 各类待同步的数量合计。 */
export function pendingTotal(account: ScrobbleAccountDTO): number {
  return account.pending + account.pending_history + account.pending_loves + account.pending_playlists;
}

/**
 * 设置 › 账号里的“听歌同步”一组：Last.fm 与 ListenBrainz 各一行。连接后，计入听歌记录的播放会发给对方，正在播放也会同步；
 * 喜欢的歌同步为红心，连接前的播放记录补发过去，ListenBrainz 还会同步个人歌单。
 * Last.fm 整页跳到对方授权，回到本页时地址带 ?lastfm=callback&token&state，这里完成连接后清掉参数。
 * 管理员在 Last.fm 一行多一个钥匙按钮，管理实例的应用密钥。
 */
export function ScrobblingSettings() {
  const { viewer } = useViewerScope();
  const status = useScrobblingStatus();
  const headingRef = useRef<HTMLHeadingElement>(null);
  useLastfmCallback();
  if (status.isError) {
    return (
      <SettingsGroup title="听歌同步">
        <FailureNotice error={status.error} context="read" title="没有读到同步状态" />
      </SettingsGroup>
    );
  }
  const data = status.data;
  if (data === undefined) return null;
  return (
    <SettingsGroup title="听歌同步" headingRef={headingRef}>
      <ServiceRow service="lastfm" account={data.lastfm} admin={viewer.role === "admin"} headingRef={headingRef} />
      <ServiceRow service="listenbrainz" account={data.listenbrainz} admin={false} headingRef={headingRef} />
    </SettingsGroup>
  );
}

/** Last.fm 授权回来：地址里有 token 与 state 时完成连接（只提交一次），随后替换掉地址参数。结果用顶部提示。 */
function useLastfmCallback() {
  const searchStr = useLocation({ select: (location) => location.searchStr });
  const navigate = useNavigate();
  const complete = useCompleteLastfm();
  const toaster = useToast();
  const handled = useRef(false);
  useEffect(() => {
    const params = new URLSearchParams(searchStr);
    if (handled.current || params.get("lastfm") !== "callback") return;
    handled.current = true;
    const token = params.get("token") ?? "";
    const state = params.get("state") ?? "";
    void navigate({ to: "/settings/account", search: {}, replace: true });
    if (token === "" || state === "") {
      toaster.show({ tone: "error", message: "Last.fm 没有完成授权，请重新连接。", key: "scrobbling-lastfm" });
      return;
    }
    complete.mutate(
      { token, state },
      {
        onSuccess: (response) => toaster.show({ tone: "success", message: `已连接 Last.fm：${response.data.lastfm.remote_username ?? ""}`, key: "scrobbling-lastfm" }),
        onError: (error) => toaster.show(failureToast(error, { title: "没有连接 Last.fm", context: "write", messages: failureMessages, key: "scrobbling-lastfm" })),
      },
    );
  }, [searchStr, navigate, complete, toaster]);
}

type RowProps = {
  service: ScrobbleService;
  account: ScrobbleAccountDTO;
  admin: boolean;
  headingRef: React.RefObject<HTMLHeadingElement | null>;
};

function ServiceRow({ service, account, admin, headingRef }: RowProps) {
  const name = serviceNames[service];
  const unavailable = service === "lastfm" && account.available === false;
  const [dialog, setDialog] = useState<"connect" | "disconnect" | "key" | null>(null);
  const authorize = useAuthorizeLastfm();
  const disconnect = useDisconnectScrobbling();
  const toaster = useToast();

  const connect = () => {
    if (service === "listenbrainz") {
      setDialog("connect");
      return;
    }
    authorize.mutate(undefined, {
      onError: (error) => toaster.show(failureToast(error, { title: "没有打开 Last.fm 授权", context: "write", messages: failureMessages, key: "scrobbling-lastfm" })),
    });
  };
  const connected = account.state !== "disconnected";
  const reauth = account.state === "reauth_required";
  const connectLabel = reauth ? "重新连接" : "连接";
  const connectBusy = authorize.isPending || authorize.isSuccess;

  return (
    <SettingRow label={name} description={describe(account, unavailable, admin)} plainLabel>
      <span className={styles.controls}>
        {admin ? <Button variant="icon" icon={<KeyRound size={16} />} label="Last.fm 应用密钥" onClick={() => setDialog("key")} /> : null}
        {service === "listenbrainz" && connected ? <PlaylistsPublicToggle value={account.playlists_public ?? false} /> : null}
        {account.state === "active" ? (
          <StatusTag icon={<Check size={14} />}>已连接</StatusTag>
        ) : unavailable ? null : (
          <Button icon={reauth ? <RefreshCw size={16} /> : <Link2 size={16} />} busy={connectBusy} onClick={connect} aria-label={`${connectLabel} ${name}`}>
            {connectLabel}
          </Button>
        )}
        {connected ? <Button variant="icon" icon={<Unplug size={16} />} label={`断开 ${name}`} onClick={() => setDialog("disconnect")} /> : null}
      </span>
      {service === "listenbrainz" ? (
        <ListenBrainzDialog
          open={dialog === "connect"}
          baseURL={account.base_url}
          onClose={(username) => {
            setDialog(null);
            if (username !== null) toaster.show({ tone: "success", message: `已连接 ListenBrainz：${username}`, key: "scrobbling-listenbrainz" });
          }}
        />
      ) : null}
      {admin ? <LastfmKeyDialog open={dialog === "key"} onClose={() => setDialog(null)} /> : null}
      <ConfirmDialog
        open={dialog === "disconnect"}
        title={`断开 ${name}？`}
        confirmLabel="断开"
        pending={disconnect.isPending}
        onCancel={() => setDialog(null)}
        onConfirm={() =>
          disconnect.mutate(service, {
            onSuccess: () => {
              setDialog(null);
              headingRef.current?.focus();
              toaster.show({ tone: "success", message: `已断开 ${name}`, key: `scrobbling-${service}` });
            },
            onError: (error) => {
              setDialog(null);
              toaster.show(failureToast(error, { title: `没有断开 ${name}`, context: "write", key: `scrobbling-${service}` }));
            },
          })
        }
      >
        <p>
          删除保存的授权{pendingTotal(account) > 0 ? "，还没同步的内容不再发送" : ""}。{name} 上已有的记录{service === "listenbrainz" ? "、红心和歌单" : "和红心"}
          都保留；以后重新连接同一个账号，会接着补齐。
        </p>
      </ConfirmDialog>
    </SettingRow>
  );
}

const reauthReasons: Record<string, string> = {
  app_key_changed: "应用密钥已更换，需要重新连接。",
};

/** 一行的说明：对方用户名、最近发送与未发条数；需要重新连接或不可用时说明原因。未连接且可用时不写。 */
function describe(account: ScrobbleAccountDTO, unavailable: boolean, admin: boolean): ReactNode {
  if (account.state === "disconnected") {
    if (!unavailable) return undefined;
    return admin ? "还没有应用密钥，点钥匙填写后成员才能连接。" : "管理员尚未配置，暂时不能连接。";
  }
  const parts: ReactNode[] = [
    <span key="user" className={styles.username}>
      {account.remote_username}
    </span>,
  ];
  if (unavailable) {
    parts.push(
      <span key="missing" className={styles.warning}>
        {admin ? "没有应用密钥，点钥匙填写。" : "管理员尚未配置，暂时不能同步。"}
      </span>,
    );
  } else if (account.state === "reauth_required") {
    parts.push(
      <span key="reauth" className={styles.warning}>
        {(account.last_error === null ? undefined : reauthReasons[account.last_error]) ?? "授权已失效，需要重新连接。"}
      </span>,
    );
  } else if (account.last_sent_at !== null) {
    parts.push(
      <time key="sent" dateTime={account.last_sent_at} title={formatDateTime(account.last_sent_at)}>
        上次同步 {formatRelativeTime(account.last_sent_at)}
      </time>,
    );
  }
  const pending = describePending(account);
  if (pending !== null) parts.push(<span key="pending">{pending}</span>);
  if (account.state === "active" && account.last_error === "upstream_unavailable" && pendingTotal(account) > 0) parts.push(<span key="retry">对方暂时不可用，稍后重试</span>);
  return <span className={styles.meta}>{parts}</span>;
}

/** 待同步：“待同步 记录 12、红心 3、歌单 1”，只列不为零的几类；都为零时不写。新播放和补发的记录合在一起算。 */
function describePending(account: ScrobbleAccountDTO): string | null {
  const counts: [string, number][] = [
    ["记录", account.pending + account.pending_history],
    ["红心", account.pending_loves],
    ["歌单", account.pending_playlists],
  ];
  const shown = counts.filter(([, count]) => count > 0).map(([label, count]) => `${label} ${count}`);
  return shown.length === 0 ? null : `待同步 ${shown.join("、")}`;
}

/**
 * ListenBrainz 歌单公开还是私有：一个图标按钮，锁表示私有、地球表示公开，按下状态即“公开”。即改即存，保存中显示刚选的值；
 * 结果用顶部提示。改后所有已同步的歌单跟着改。
 */
function PlaylistsPublicToggle({ value }: { value: boolean }) {
  const save = useSetPlaylistsPublic();
  const toaster = useToast();
  const shown = save.isPending ? save.variables : value;
  return (
    <Button
      variant="icon"
      icon={shown ? <Globe size={16} /> : <Lock size={16} />}
      label="公开同步到 ListenBrainz 的歌单"
      tooltip={shown ? "歌单公开：所有人都能在 ListenBrainz 上看到。点按改为私有" : "歌单私有：只有你能在 ListenBrainz 上看到。点按改为公开"}
      aria-pressed={shown}
      busy={save.isPending}
      onClick={() =>
        save.mutate(!shown, {
          onSuccess: (response) =>
            toaster.show({
              tone: "success",
              message: response.data.listenbrainz.playlists_public === true ? "ListenBrainz 上的歌单已改为公开" : "ListenBrainz 上的歌单已改为私有",
              key: "scrobbling-playlists-public",
            }),
          onError: (error) =>
            toaster.show(failureToast(error, { title: "没有改成", context: "write", messages: { not_connected: "ListenBrainz 已经断开，请先连接。" }, key: "scrobbling-playlists-public" })),
        })
      }
    />
  );
}
