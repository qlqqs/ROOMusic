import { PlayButton } from "../../shared/ui";
import { useArtistPlayback } from "./artist-playback";
import styles from "./artist-row-play.module.css";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/**
 * 艺人列表一行的播放键（由 app 组合进 artists 的列表，artists 不导入 player）：按专辑顺序放这位艺人的全部曲目，替换当前队列。
 * 显隐由列表行负责（悬停或聚焦时盖在圆章上，触屏不显示）。结果只在有新信息时显示，“已选择 N 首”只给读屏。
 */
export function ArtistRowPlay({ artistId, name, placement = "row" }: { artistId: string; name: string; /** row：艺人列表行里盖在圆章上；card：搜索结果卡片的头像右下角。 */ placement?: "row" | "card" }) {
  const m = useMessages(routeMessages);
  const playback = useArtistPlayback(artistId);
  return (
    <>
      <PlayButton
        size={placement === "row" ? "bar" : "card"}
        tone={placement === "row" ? "ink" : "accent"}
        label={m.playArtist(name)}
        disabled={playback.disabledReason !== null}
        busy={playback.pending !== null}
        onClick={() => playback.start("album")}
      />
      <p role="status" className={playback.brief.quiet ? styles.quiet : styles.notice}>
        {playback.brief.text}
      </p>
    </>
  );
}
