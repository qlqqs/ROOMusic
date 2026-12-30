import { Disc3 } from "lucide-react";
import { type CSSProperties, useState } from "react";
import { Button } from "../../../shared/ui";
import type { ArtworkDTO } from "../api/decoders";
import { artworkPath } from "../api/endpoints";
import styles from "./cover.module.css";
import { useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

type CoverProps = {
  /** 接口给的封面摘要；没有封面时为 null。 */
  artwork: ArtworkDTO | null;
  title: string;
  /**
   * card：列表卡片里的装饰（标题已在链接名称里）；detail：详情页，封面有替代文字，失败后可以重新加载；
   * thumb：列表行与搜索建议里的小缩略图（装饰），没有裱边；没有封面或加载失败时是同一枚唱片图标，不排标题、也不给重试。
   */
  variant: "card" | "detail" | "thumb";
  /** thumb 的边长档：24（发行标签）、36、40、48、96px（对比的列头）；不给时铺满父元素给的宽度。 */
  size?: ThumbSize | undefined;
};

export type ThumbSize = 24 | 36 | 40 | 48 | 96;

/** 边长超过这个值的缩略图取 512 的图：128 的图放到 96px 在高分屏上发虚。 */
const LARGE_THUMB = 64;

/**
 * 带裱边的正方形封面，四种状态各自可见：加载中（同尺寸的静态底色）、已加载、没有封面（浅底上一枚唱片图标）、
 * 加载失败（同样的占位加“封面无法加载”）。占位里不再排标题：标题就在旁边（卡片标题、详情页的 h1），排两遍只是重复。
 * 不加滤镜、不裁切真实封面，只引用同源的封面接口，不拉外部图片。
 */
export function Cover({ artwork, title, variant, size }: CoverProps) {
  const m = useMessages(catalogMessages);
  const [attempt, setAttempt] = useState(0);
  if (variant === "thumb") return <ThumbCover key={artwork?.resource_id ?? "none"} artwork={artwork} size={size} />;
  if (artwork === null) {
    return (
      <div className={styles.cover} data-variant={variant} aria-hidden={variant === "card" ? true : undefined}>
        <div className={styles.frame} data-state="none" role={variant === "detail" ? "img" : undefined} aria-label={variant === "detail" ? m.noCover(title) : undefined}>
          <Placeholder />
        </div>
      </div>
    );
  }
  // 换了封面或点了“重新加载封面”，就用新的 key 重新挂载图片：状态回到“加载中”，浏览器重新发请求。
  return <CoverImage key={`${artwork.resource_id}#${attempt}`} artwork={artwork} title={title} variant={variant} onRetry={() => setAttempt((count) => count + 1)} />;
}

function CoverImage({ artwork, title, variant, onRetry }: CoverProps & { artwork: ArtworkDTO; onRetry: () => void }) {
  const m = useMessages(catalogMessages);
  const [state, setState] = useState<"loading" | "loaded" | "failed">("loading");
  return (
    <div className={styles.cover} data-variant={variant} aria-hidden={variant === "card" ? true : undefined}>
      <div className={styles.frame} data-state={state}>
        {state === "failed" ? (
          <Placeholder caption={m.coverFailed} />
        ) : (
          <img
            className={styles.image}
            src={artworkPath(artwork.resource_id, 512)}
            width={artwork.width}
            height={artwork.height}
            alt={variant === "card" ? "" : m.coverAlt(title)}
            loading={variant === "card" ? "lazy" : "eager"}
            decoding="async"
            onLoad={() => setState("loaded")}
            onError={() => setState("failed")}
          />
        )}
      </div>
      {state === "failed" && variant === "detail" ? <Button onClick={onRetry}>{m.reloadCover}</Button> : null}
    </div>
  );
}

/** 小缩略图：同尺寸底色上懒加载图片，不裁切；没有封面或加载失败时是唱片图标。整个是装饰，名称在旁边的链接里。 */
function ThumbCover({ artwork, size }: { artwork: ArtworkDTO | null; size: ThumbSize | undefined }) {
  const [failed, setFailed] = useState(false);
  const showImage = artwork !== null && !failed;
  const style = size === undefined ? undefined : ({ "--thumb-size": `${size}px` } as CSSProperties);
  return (
    <span className={styles.thumb} data-state={showImage ? "image" : "none"} style={style} aria-hidden="true">
      {showImage ? (
        <img
          className={styles.thumbImage}
          src={artworkPath(artwork.resource_id, size !== undefined && size > LARGE_THUMB ? 512 : 128)}
          width={artwork.width}
          height={artwork.height}
          alt=""
          loading="lazy"
          decoding="async"
          onError={() => setFailed(true)}
        />
      ) : (
        <Disc3 strokeWidth={1.5} />
      )}
    </span>
  );
}

// 图标只是装饰：卡片里封面整体对读屏隐藏，详情页由外层的 role="img" 给出“《专辑》没有封面”。
function Placeholder({ caption }: { caption?: string }) {
  return (
    <span className={styles.placeholder}>
      <Disc3 className={styles.placeholderIcon} strokeWidth={1.25} aria-hidden="true" />
      {caption === undefined ? null : <span className={styles.caption}>{caption}</span>}
    </span>
  );
}
