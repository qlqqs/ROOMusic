import { defineMessages } from "../i18n";

/** shared/lib 的格式化文字：相对时间与口语时长。 */
export const libMessages = defineMessages({
  zh: {
    justNow: "刚刚",
    today: "今天",
    minutesAgo: (n: number) => `${n} 分钟前`,
    hoursAgo: (n: number) => `${n} 小时前`,
    yesterday: "昨天",
    tomorrowAt: (time: string) => `明天 ${time}`,
    daysAgo: (n: number) => `${n} 天前`,
    seconds: (n: number) => `${n} 秒`,
    minutes: (n: number) => `${n} 分钟`,
    hours: (h: string) => `${h} 小时`,
    hoursMinutes: (h: string, m: number) => `${h} 小时 ${m} 分钟`,
  },
  en: {
    justNow: "Just now",
    today: "Today",
    minutesAgo: (n) => (n === 1 ? "1 minute ago" : `${n} minutes ago`),
    hoursAgo: (n) => (n === 1 ? "1 hour ago" : `${n} hours ago`),
    yesterday: "Yesterday",
    tomorrowAt: (time) => `tomorrow ${time}`,
    daysAgo: (n) => `${n} days ago`,
    seconds: (n) => `${n} sec`,
    minutes: (n) => `${n} min`,
    hours: (h) => `${h} hr`,
    hoursMinutes: (h, m) => `${h} hr ${m} min`,
  },
});
