import { Heart } from "lucide-react";
import { useEffect, useEffectEvent } from "react";
import { Button, VisuallyHidden } from "../../../shared/ui";
import type { FavoriteKind } from "../api/decoders";
import { favoriteFailureText, uncertainFavoriteText, useFavoriteToggle } from "../hooks/use-favorite-toggle";
import { useFavoriteStatus } from "./favorite-status-scope";
import styles from "./favorite-button.module.css";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

export type FavoriteTarget = { kind: FavoriteKind; id: string; title: string };

type FavoriteButtonProps = {
  target: FavoriteTarget;
  /**
   * 切换失败的那句话放在哪里：默认显示在心形旁边；“screen-reader”只给读屏（播放器栏放不下）；
   * 传入函数时交给调用方显示（曲目行把它和播放的提示放在同一行），开始新的切换时先收到空字符串。
   */
  message?: "visible" | "screen-reader" | ((text: string) => void);
};

/**
 * 心形：切换按钮（aria-pressed），读屏名称是“收藏《标题》”（艺人写“收藏“名字””：书名号只用于作品名），已收藏为实心。状态来自所在的 FavoriteStatusScope；
 * 点下去先按新状态显示，失败时回到原状态并说一句。同一目标的切换还没结束时，再点不起作用。
 * 结果不确定（写请求可能已经执行）时，所有位置的这个目标都保持忙碌，直到重新读到确定的状态；重读也失败时仍然不能切换，
 * 旁边说一句并给“重新读取”。
 */
export function FavoriteButton({ target, message = "visible" }: FavoriteButtonProps) {
  const m = useMessages(personalMessages);
  const subject = target.kind === "artist" ? m.artistName(target.title) : m.work(target.title);
  const status = useFavoriteStatus();
  const { toggle, failure } = useFavoriteToggle(target.kind, target.id);
  const pressed = status.statusOf(target.kind, target.id);
  const unconfirmed = status.unconfirmedOf(target.kind, target.id);
  const busy = status.pendingOf(target.kind, target.id) || unconfirmed;
  const waiting = unconfirmed && !status.refreshing;
  const uncertainText = uncertainFavoriteText(unconfirmed, waiting, failure);
  const text = uncertainText ?? (failure === null ? "" : favoriteFailureText(failure));
  const hint = pressed === undefined ? (status.failed ? m.favoriteLoadFailed : m.favoriteLoading) : pressed ? m.unfavorite : m.favorite;
  const report = typeof message === "function" ? message : undefined;
  const reportUncertain = useEffectEvent((value: string) => report?.(value));
  useEffect(() => {
    if (uncertainText !== null) reportUncertain(uncertainText);
  }, [uncertainText]);
  const button = (
    <Button
      variant="icon"
      icon={<Heart size={16} fill={pressed === true ? "currentColor" : "none"} />}
      label={m.favoriteSubject(subject)}
      aria-pressed={pressed ?? false}
      tooltip={hint}
      disabled={pressed === undefined}
      busy={busy}
      onClick={() => {
        if (pressed === undefined) return;
        report?.("");
        toggle(!pressed, { onFailed: (result) => report?.(favoriteFailureText(result)) });
      }}
    />
  );
  const retry = waiting ? (
    <Button aria-label={m.reloadFavorite(subject)} onClick={status.reread}>
      {m.reload}
    </Button>
  ) : null;
  if (report !== undefined) {
    return (
      <span className={styles.favorite}>
        {button}
        {retry}
      </span>
    );
  }
  return (
    <span className={styles.favorite}>
      {button}
      {message === "visible" ? (
        <span role="status" className={styles.message}>
          {text}
        </span>
      ) : (
        <VisuallyHidden>
          <span role="status">{text}</span>
        </VisuallyHidden>
      )}
      {retry}
    </span>
  );
}
