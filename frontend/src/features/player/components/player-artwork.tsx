import { Disc3 } from "lucide-react";
import { useState } from "react";
import { type ArtworkSize, artworkPath } from "../../catalog";
import type { PlayerTrack } from "../engine/queue";
import styles from "./player-artwork.module.css";
import { useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

/**
 * 保留原图比例，不裁切；没有封面或加载失败时保留同尺寸的唱片标记。
 * frame 是播放栏与全屏的裱边封面；thumb 是队列与“接下来”里的小缩略图（与 catalog 的 Cover thumb 同一外观），尺寸由父元素给，滚到附近才加载。
 * size 是取图的档位：播放栏与小缩略图用默认的 128，全屏唱片用 1024。
 */
export function PlayerArtwork({ track, variant = "frame", size = 128 }: { track: PlayerTrack; variant?: "frame" | "thumb"; size?: ArtworkSize }) {
  const m = useMessages(playerMessages);
  const [failedId, setFailedId] = useState<string | null>(null);
  const artworkId = track.artworkId === failedId ? null : track.artworkId;
  return (
    <div className={styles.cover} data-variant={variant} data-state={artworkId === null ? "none" : "image"}>
      {artworkId === null ? (
        <Disc3 aria-label={m.noArtwork} {...(variant === "thumb" ? { strokeWidth: 1.5 } : { size: 32 })} />
      ) : (
        <img src={artworkPath(artworkId, size)} alt={m.artworkAlt(track.albumTitle)} loading={variant === "thumb" ? "lazy" : undefined} onError={() => setFailedId(artworkId)} />
      )}
    </div>
  );
}
