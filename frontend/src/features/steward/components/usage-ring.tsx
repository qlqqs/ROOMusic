import styles from "./usage-ring.module.css";

/** 占用到这个比例起，圆环改用警示色。 */
export const RING_WARNING_RATIO = 0.8;

const RADIUS = 7.5;
const CIRCUMFERENCE = 2 * Math.PI * RADIUS;

/** 上下文占用的圆环：轨道是浅灰，弧线是强调色，占用到 80% 起是警示色。只是图形，说明由外层按钮给出。 */
export function UsageRing({ ratio, size }: { ratio: number; size: number }) {
  const clamped = Math.min(Math.max(ratio, 0), 1);
  const arc = clamped * CIRCUMFERENCE;
  // 与读屏、说明里的百分比一致：按四舍五入后的整数百分比判断。
  const high = Math.round(clamped * 100) >= RING_WARNING_RATIO * 100;
  return (
    <svg className={styles.ring} data-high={high ? "" : undefined} width={size} height={size} viewBox="0 0 20 20" aria-hidden="true">
      <circle className={styles.track} cx="10" cy="10" r={RADIUS} />
      {arc === 0 ? null : <circle className={styles.arc} cx="10" cy="10" r={RADIUS} strokeDasharray={`${arc} ${CIRCUMFERENCE}`} />}
    </svg>
  );
}
