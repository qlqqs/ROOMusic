import { useLocation, useNavigate } from "@tanstack/react-router";
import { Check, Globe, KeyRound, Link2, Lock, RefreshCw, Unplug } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { formatDateTime, formatRelativeTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, failureToast, QueryFailure, SettingRow, SettingsGroup, StatusTag, useToast } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import type { ScrobbleAccountDTO } from "../api/decoders";
import type { ScrobbleService } from "../api/endpoints";
import { useAuthorizeLastfm, useCompleteLastfm, useDisconnectScrobbling, useScrobblingStatus, useSetPlaylistsPublic } from "../hooks/use-scrobbling";
import { LastfmKeyDialog } from "./lastfm-key-dialog";
import { ListenBrainzDialog } from "./listenbrainz-dialog";
import styles from "./scrobbling.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { scrobblingMessages } from "../messages";

export const serviceNames: Record<ScrobbleService, string> = { lastfm: "Last.fm", listenbrainz: "ListenBrainz" };

const failureMessages = {
  get invalid_state() { return messagesFor(scrobblingMessages).invalidState; },
  get invalid_credential() { return messagesFor(scrobblingMessages).invalidCredential; },
  get lastfm_unavailable() { return messagesFor(scrobblingMessages).lastfmUnavailable; },
  get address_not_allowed() { return messagesFor(scrobblingMessages).serviceAddressNotAllowed; },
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
  const m = useMessages(scrobblingMessages);
  const { viewer } = useViewerScope();
  const status = useScrobblingStatus();
  const headingRef = useRef<HTMLHeadingElement>(null);
  useLastfmCallback();
  if (status.isError) {
    return (
      <SettingsGroup title={m.scrobbling}>
        <QueryFailure query={status} context="read" title={m.statusLoadFailed} />
      </SettingsGroup>
    );
  }
  const data = status.data;
  if (data === undefined) return null;
  return (
    <SettingsGroup title={m.scrobbling} headingRef={headingRef}>
      <ServiceRow service="lastfm" account={data.lastfm} admin={viewer.role === "admin"} headingRef={headingRef} />
      <ServiceRow service="listenbrainz" account={data.listenbrainz} admin={false} headingRef={headingRef} />
    </SettingsGroup>
  );
}

/** Last.fm 授权回来：地址里有 token 与 state 时完成连接（只提交一次），随后替换掉地址参数。结果用顶部提示。 */
function useLastfmCallback() {
  const m = useMessages(scrobblingMessages);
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
      toaster.show({ tone: "error", message: m.lastfmIncomplete, key: "scrobbling-lastfm" });
      return;
    }
    complete.mutate(
      { token, state },
      {
        onSuccess: (response) => toaster.show({ tone: "success", message: m.connectedTo("Last.fm", response.data.lastfm.remote_username ?? ""), key: "scrobbling-lastfm" }),
        onError: (error) => toaster.show(failureToast(error, { title: m.connectFailedTo("Last.fm"), context: "write", messages: failureMessages, key: "scrobbling-lastfm" })),
      },
    );
  }, [searchStr, navigate, complete, toaster, m]);
}

type RowProps = {
  service: ScrobbleService;
  account: ScrobbleAccountDTO;
  admin: boolean;
  headingRef: React.RefObject<HTMLHeadingElement | null>;
};

function ServiceRow({ service, account, admin, headingRef }: RowProps) {
  const m = useMessages(scrobblingMessages);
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
      onError: (error) => toaster.show(failureToast(error, { title: m.openAuthFailed, context: "write", messages: failureMessages, key: "scrobbling-lastfm" })),
    });
  };
  const connected = account.state !== "disconnected";
  const reauth = account.state === "reauth_required";
  const connectLabel = reauth ? m.reconnect : m.connect;
  const connectBusy = authorize.isPending || authorize.isSuccess;

  return (
    <SettingRow label={name} description={describe(account, unavailable, admin)} plainLabel>
      <span className={styles.controls}>
        {admin ? <Button variant="icon" icon={<KeyRound size={16} />} label={m.keyTitle} onClick={() => setDialog("key")} /> : null}
        {service === "listenbrainz" && connected ? <PlaylistsPublicToggle value={account.playlists_public ?? false} /> : null}
        {account.state === "active" ? (
          <StatusTag icon={<Check size={14} />}>{m.connected}</StatusTag>
        ) : unavailable ? null : (
          <Button icon={reauth ? <RefreshCw size={16} /> : <Link2 size={16} />} busy={connectBusy} onClick={connect} aria-label={`${connectLabel} ${name}`}>
            {connectLabel}
          </Button>
        )}
        {connected ? <Button variant="icon" icon={<Unplug size={16} />} label={m.disconnectNamed(name)} onClick={() => setDialog("disconnect")} /> : null}
      </span>
      {service === "listenbrainz" ? (
        <ListenBrainzDialog
          open={dialog === "connect"}
          baseURL={account.base_url}
          onClose={(username) => {
            setDialog(null);
            if (username !== null) toaster.show({ tone: "success", message: m.connectedTo("ListenBrainz", username), key: "scrobbling-listenbrainz" });
          }}
        />
      ) : null}
      {admin ? <LastfmKeyDialog open={dialog === "key"} onClose={() => setDialog(null)} /> : null}
      <ConfirmDialog
        open={dialog === "disconnect"}
        title={m.disconnectQuestion(name)}
        confirmLabel={m.disconnect}
        pending={disconnect.isPending}
        onCancel={() => setDialog(null)}
        onConfirm={() =>
          disconnect.mutate(service, {
            onSuccess: () => {
              setDialog(null);
              headingRef.current?.focus();
              toaster.show({ tone: "success", message: m.disconnected(name), key: `scrobbling-${service}` });
            },
            onError: (error) => {
              setDialog(null);
              toaster.show(failureToast(error, { title: m.disconnectFailed(name), context: "write", key: `scrobbling-${service}` }));
            },
          })
        }
      >
        <p>
          {m.disconnectBody(name, pendingTotal(account) > 0, service === "listenbrainz")}
        </p>
      </ConfirmDialog>
    </SettingRow>
  );
}

const reauthReasons: Record<string, string> = {
  get app_key_changed() { return messagesFor(scrobblingMessages).appKeyChanged; },
};

/** 一行的说明：对方用户名、最近发送与未发条数；需要重新连接或不可用时说明原因。未连接且可用时不写。 */
function describe(account: ScrobbleAccountDTO, unavailable: boolean, admin: boolean): ReactNode {
  const m = messagesFor(scrobblingMessages);
  if (account.state === "disconnected") {
    if (!unavailable) return undefined;
    return admin ? m.noKeyAdmin : m.notConfigured;
  }
  const parts: ReactNode[] = [
    <span key="user" className={styles.username}>
      {account.remote_username}
    </span>,
  ];
  if (unavailable) {
    parts.push(
      <span key="missing" className={styles.warning}>
        {admin ? m.noKeyAdminShort : m.notConfiguredSync}
      </span>,
    );
  } else if (account.state === "reauth_required") {
    parts.push(
      <span key="reauth" className={styles.warning}>
        {(account.last_error === null ? undefined : reauthReasons[account.last_error]) ?? m.authExpired}
      </span>,
    );
  } else if (account.last_sent_at !== null) {
    parts.push(
      <time key="sent" dateTime={account.last_sent_at} title={formatDateTime(account.last_sent_at)}>
        {m.lastSynced} {formatRelativeTime(account.last_sent_at)}
      </time>,
    );
  }
  const pending = describePending(account);
  if (pending !== null) parts.push(<span key="pending">{pending}</span>);
  if (account.state === "active" && account.last_error === "upstream_unavailable" && pendingTotal(account) > 0) parts.push(<span key="retry">{m.retryLater}</span>);
  return <span className={styles.meta}>{parts}</span>;
}

/** 待同步：“待同步 记录 12、红心 3、歌单 1”，只列不为零的几类；都为零时不写。新播放和补发的记录合在一起算。 */
function describePending(account: ScrobbleAccountDTO): string | null {
  const m = messagesFor(scrobblingMessages);
  const counts: [string, number][] = [
    [m.pendingScrobbles, account.pending + account.pending_history],
    [m.pendingLoves, account.pending_loves],
    [m.pendingPlaylists, account.pending_playlists],
  ];
  const shown = counts.filter(([, count]) => count > 0).map(([label, count]) => m.pendingItem(label, count));
  return shown.length === 0 ? null : m.pending(shown);
}

/**
 * ListenBrainz 歌单公开还是私有：一个图标按钮，锁表示私有、地球表示公开，按下状态即“公开”。即改即存，保存中显示刚选的值；
 * 结果用顶部提示。改后所有已同步的歌单跟着改。
 */
function PlaylistsPublicToggle({ value }: { value: boolean }) {
  const m = useMessages(scrobblingMessages);
  const save = useSetPlaylistsPublic();
  const toaster = useToast();
  const shown = save.isPending ? save.variables : value;
  return (
    <Button
      variant="icon"
      icon={shown ? <Globe size={16} /> : <Lock size={16} />}
      label={m.publicPlaylists}
      tooltip={shown ? m.publicTip : m.privateTip}
      aria-pressed={shown}
      busy={save.isPending}
      onClick={() =>
        save.mutate(!shown, {
          onSuccess: (response) =>
            toaster.show({
              tone: "success",
              message: response.data.listenbrainz.playlists_public === true ? m.madePublic : m.madePrivate,
              key: "scrobbling-playlists-public",
            }),
          onError: (error) =>
            toaster.show(failureToast(error, { title: m.changeFailed, context: "write", messages: { not_connected: m.notConnected }, key: "scrobbling-playlists-public" })),
        })
      }
    />
  );
}
