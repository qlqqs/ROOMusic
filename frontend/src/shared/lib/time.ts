import { messagesFor } from "../i18n";
import { libMessages } from "./messages";

/** 显示用的“未知”占位：时间缺失或无法解析时不写成 0 或虚构的值。 */
export const UNKNOWN_TIME = "—";

/**
 * 把 RFC 3339 时间格式化为 `YYYY-MM-DD HH:mm`，默认按浏览器所在时区显示；
 * timeZone 只用于测试或需要固定时区的场合。
 */
export function formatDateTime(value: string, timeZone?: string): string {
  const part = partsOf(value, timeZone);
  return part === null ? UNKNOWN_TIME : `${part("year")}-${part("month")}-${part("day")} ${part("hour")}:${part("minute")}`;
}

/** 把 RFC 3339 时间格式化为 `HH:mm`（24 小时制），时区规则与 formatDateTime 相同。 */
export function formatTime(value: string, timeZone?: string): string {
  const part = partsOf(value, timeZone);
  return part === null ? UNKNOWN_TIME : `${part("hour")}:${part("minute")}`;
}

/** 把 RFC 3339 时间格式化为 `YYYY-MM-DD`，时区规则与 formatDateTime 相同。 */
export function formatDate(value: string, timeZone?: string): string {
  const part = partsOf(value, timeZone);
  return part === null ? UNKNOWN_TIME : `${part("year")}-${part("month")}-${part("day")}`;
}

/** 按时区拆出年月日时分；无法解析时是 null。 */
function partsOf(value: string, timeZone: string | undefined) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return null;
  // 只取数字部分拼成 YYYY-MM-DD HH:mm，两种语言都这样写，所以不随界面语言变。
  const parts = new Intl.DateTimeFormat("zh-CN", {
    timeZone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).formatToParts(date);
  return (type: Intl.DateTimeFormatPartTypes) => parts.find((candidate) => candidate.type === type)?.value ?? "";
}

const MINUTE_MS = 60_000;
const HOUR_MS = 60 * MINUTE_MS;
/** “N 天前”最多写到这么多天，再早就写日期。 */
const RELATIVE_MAX_DAYS = 7;

/** 按时区取出的日历日（年月日），换成 UTC 零点的毫秒数，两天相减就是相差的日历天数。 */
function calendarDayOf(value: Date, timeZone: string | undefined): number {
  const parts = new Intl.DateTimeFormat("en-US", { timeZone, year: "numeric", month: "numeric", day: "numeric" }).formatToParts(value);
  const part = (type: Intl.DateTimeFormatPartTypes) => Number(parts.find((candidate) => candidate.type === type)?.value);
  return Date.UTC(part("year"), part("month") - 1, part("day"));
}

/** 按日历日分组用的键（浏览器所在时区的 `YYYY-MM-DD`）；无法解析时是 null。 */
export function calendarDayKey(value: string, timeZone?: string): string | null {
  const key = formatDate(value, timeZone);
  return key === UNKNOWN_TIME ? null : key;
}

/** 日期分组的标题：当天写“今天”，前一天写“昨天”，更早写日期（`YYYY-MM-DD`）。天数按日历日计，规则与 formatRelativeTime 相同。 */
export function formatDayLabel(value: string, now: number = Date.now(), timeZone?: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return UNKNOWN_TIME;
  const m = messagesFor(libMessages);
  const days = Math.round((calendarDayOf(new Date(now), timeZone) - calendarDayOf(date, timeZone)) / (24 * HOUR_MS));
  if (days <= 0) return m.today;
  if (days === 1) return m.yesterday;
  return formatDate(value, timeZone);
}

/** 将来的时刻：当天只写 `HH:mm`，第二天写“明天 HH:mm”，再往后写日期和时间。天数按日历日计，规则与 formatRelativeTime 相同。 */
export function formatUpcomingTime(value: string, now: number = Date.now(), timeZone?: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return UNKNOWN_TIME;
  const days = Math.round((calendarDayOf(date, timeZone) - calendarDayOf(new Date(now), timeZone)) / (24 * HOUR_MS));
  if (days <= 0) return formatTime(value, timeZone);
  if (days === 1) return messagesFor(libMessages).tomorrowAt(formatTime(value, timeZone));
  return formatDateTime(value, timeZone);
}

/**
 * 相对时间：不到 1 分钟写“刚刚”，不到 1 小时写“N 分钟前”，同一天写“N 小时前”，前一天写“昨天”，两到六天写“N 天前”，
 * 七天及更早写日期（`YYYY-MM-DD`）。天数按日历日（浏览器所在时区）而不是 24 小时计。比 now 晚的时间（时钟偏差）也写“刚刚”。
 * now 与 timeZone 只用于测试或需要固定时间的场合。
 */
export function formatRelativeTime(value: string, now: number = Date.now(), timeZone?: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return UNKNOWN_TIME;
  const elapsed = now - date.getTime();
  const m = messagesFor(libMessages);
  if (elapsed < MINUTE_MS) return m.justNow;
  if (elapsed < HOUR_MS) return m.minutesAgo(Math.floor(elapsed / MINUTE_MS));
  const days = Math.round((calendarDayOf(new Date(now), timeZone) - calendarDayOf(date, timeZone)) / (24 * HOUR_MS));
  if (days <= 0) return m.hoursAgo(Math.floor(elapsed / HOUR_MS));
  if (days === 1) return m.yesterday;
  if (days < RELATIVE_MAX_DAYS) return m.daysAgo(days);
  return formatDate(value, timeZone);
}
