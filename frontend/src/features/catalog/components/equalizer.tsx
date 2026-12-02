import styles from "./equalizer.module.css";

/** 曲目号位置的音柱：装饰性的，当前曲目的状态由标题旁只给读屏的文字说明。只在 playing 时跳动（减少动态效果时静止）。 */
export function Equalizer({ playing }: { playing: boolean }) {
  return (
    <span className={styles.eq} data-playing={playing ? "" : undefined} aria-hidden="true">
      <i />
      <i />
      <i />
    </span>
  );
}
