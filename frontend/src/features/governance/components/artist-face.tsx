import { useState } from "react";
import { artworkPath } from "../../catalog";
import styles from "./artist-face.module.css";

/**
 * 艺人的小头像：有自动整理补上的艺人图片就用图片，没有或加载失败时是名字的第一个字。只是装饰，名字在旁边。
 */
export function ArtistFace({ name, image, size = 44 }: { name: string; image: string | null; size?: number }) {
  const [failed, setFailed] = useState(false);
  const initial = [...name.trim()][0]?.toUpperCase() ?? "?";
  return (
    <span className={styles.face} style={{ width: size, height: size, fontSize: Math.round(size * 0.38) }} aria-hidden="true">
      {image === null || failed ? initial : <img src={artworkPath(image, 128)} alt="" className={styles.image} loading="lazy" decoding="async" onError={() => setFailed(true)} />}
    </span>
  );
}
