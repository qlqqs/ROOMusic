import { Link } from "@tanstack/react-router";
import { Disc3, Music } from "lucide-react";
import { useMessages } from "../../../shared/i18n";
import { useMediaQuery } from "../../../shared/lib/use-media-query";
import { LinkSegments } from "../../../shared/ui";
import { catalogMessages } from "../messages";
import styles from "./library-switch.module.css";

/**
 * 窄屏（<768px）专辑页与歌曲页顶部的“专辑 | 歌曲”切换：底部标签栏只有五格，歌曲归在“专辑”标签下，从这里进。
 * 宽屏侧栏里两者各有入口，这里不渲染。放在页头标题上方（Page 的 back 插槽），不打断“页头后第一个区块不画上边线”。
 * 切换不带列表的筛选与页码（两个列表的条件互不相通）。
 */
export function LibrarySwitch({ current }: { current: "albums" | "songs" }) {
  const m = useMessages(catalogMessages);
  const narrow = useMediaQuery("(max-width: 767px)");
  if (!narrow) return null;
  return (
    <div className={styles.switch}>
      <LinkSegments
        label={m.librarySwitch}
        variant="segments"
        items={[
          { key: "albums", label: m.albumsLabel, icon: <Disc3 size={16} />, current: current === "albums", accessibleName: m.albumsLabel },
          { key: "songs", label: m.songs, icon: <Music size={16} />, current: current === "songs", accessibleName: m.songs },
        ]}
        renderLink={(item, props) => <Link to={item.key === "songs" ? "/songs" : "/albums"} {...props} />}
      />
    </div>
  );
}
