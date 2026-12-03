import { Link, useRouterState } from "@tanstack/react-router";
import { useId } from "react";
import { GlobalSearchBox } from "../../features/search";
import { toggleDock, useDockState, useStewardActivity, useStewardEntry, type StewardActivity } from "../../features/steward";
import { useTooltip } from "../../shared/ui";
import { StewardIcon } from "./nav-items";
import { StewardMarks, stewardStatusText } from "./steward-marks";
import { useSearchTrackPlay } from "../routes/search-playback";
import { UserMenu } from "./user-menu";
import styles from "./top-bar.module.css";

/** 管家卡片的元素 ID：顶栏管家按钮的 aria-controls 指向它。 */
export const STEWARD_DOCK_ID = "steward-dock";
/** 顶栏的管家按钮：卡片收起后焦点回到这里。 */
export const STEWARD_ENTRY_ID = "steward-entry";

/**
 * 宽屏（≥768px）主内容上方的顶栏：左边全局搜索（聚焦时展开，建议里的曲目可以直接播放），右边管家按钮与当前用户的头像菜单。窄屏不渲染（外壳另有顶栏与标签栏）。
 */
export function TopBar({ searchQuery }: { searchQuery: string | undefined }) {
  const steward = useStewardEntry();
  const { onPlayTrack, nowPlaying } = useSearchTrackPlay();
  return (
    <div className={styles.bar}>
      <GlobalSearchBox currentQuery={searchQuery} onPlayTrack={onPlayTrack} nowPlaying={nowPlaying} className={styles.search} />
      <div className={styles.actions}>
        {steward.available ? <StewardButton name={steward.name} /> : null}
        <UserMenu />
      </div>
    </div>
  );
}

/**
 * 管家按钮：名字取自设置，在提示与读屏名里。在别的页面上点它开合浮起的管家卡片（aria-expanded 表达开合）；
 * 在整页对话里它是当前项（链接）。记号：有对话在回答时外圈转动的金线，等你确认的项数在右上角，有新回答时右上角圆点（数字优先）；
 * 说明经 aria-describedby 读到。
 */
function StewardButton({ name }: { name: string }) {
  const activity: StewardActivity = useStewardActivity();
  const onPage = useRouterState({ select: (state) => state.location.pathname === "/steward" || state.location.pathname.startsWith("/steward/") });
  const dock = useDockState();
  const descriptionId = useId();
  const tip = useTooltip(name);
  const status = stewardStatusText(activity);
  const described = status === "" ? undefined : descriptionId;
  const content = (
    <>
      <StewardIcon size={18} aria-hidden="true" />
      <StewardMarks activity={activity} size={36} variant="topbar" />
    </>
  );
  return (
    <>
      {onPage ? (
        <Link to="/steward" className={styles.iconButton} aria-label={name} aria-current="page" aria-describedby={described} {...tip.triggerProps}>
          {content}
        </Link>
      ) : (
        <button
          type="button"
          id={STEWARD_ENTRY_ID}
          className={styles.iconButton}
          aria-label={name}
          aria-expanded={dock.open}
          aria-controls={dock.open ? STEWARD_DOCK_ID : undefined}
          aria-describedby={described}
          onClick={toggleDock}
          {...tip.triggerProps}
        >
          {content}
        </button>
      )}
      {tip.tooltip}
      {described === undefined ? null : (
        <span id={descriptionId} hidden>
          {status}
        </span>
      )}
    </>
  );
}
