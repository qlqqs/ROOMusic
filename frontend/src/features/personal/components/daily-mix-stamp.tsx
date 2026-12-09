import { perLocale } from "../../../shared/i18n";
import styles from "./daily-mix-stamp.module.css";

// 日期是解码时核对过的日历日（YYYY-MM-DD），按 UTC 拆出月份与星期，不随浏览器时区偏移一天。
const stampFormats = perLocale((locale) => ({
  month: new Intl.DateTimeFormat(locale, { month: "short", timeZone: "UTC" }),
  weekday: new Intl.DateTimeFormat(locale, { weekday: "short", timeZone: "UTC" }),
}));

function partsOf(date: string) {
  const [year, month, day] = date.split("-").map(Number);
  if (year === undefined || month === undefined || day === undefined) return null;
  const value = new Date(Date.UTC(year, month - 1, day));
  if (Number.isNaN(value.getTime())) return null;
  const formats = stampFormats();
  return { day: String(day), month: formats.month.format(value), weekday: formats.weekday.format(value) };
}

/**
 * 每日推荐封面左下角的日期签：一张小纸签写着日、月与星期，一眼看出是哪一天的推荐。装饰性的（日期在旁边的文字里）。
 * small 用在歌单网格的卡片上。
 */
export function DailyMixStamp({ date, small = false }: { date: string; small?: boolean }) {
  const parts = partsOf(date);
  if (parts === null) return null;
  return (
    <span className={styles.stamp} data-small={small ? "" : undefined} aria-hidden="true">
      <span className={styles.day}>{parts.day}</span>
      <span className={styles.month}>{parts.month}</span>
      <span className={styles.weekday}>{parts.weekday}</span>
    </span>
  );
}
