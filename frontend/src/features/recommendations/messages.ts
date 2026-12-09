import { defineMessages } from "../../shared/i18n";
import { formatCount } from "../../shared/lib/number";

const n = formatCount;

export const recommendationMessages = defineMessages({
  zh: {
    dailyMix: "每日推荐",
    dailyMixDescription: "每天 0 点按每个人的收听记录生成约 50 首，出现在概览和“我的歌单”里，第三方客户端也能看到。对所有账号生效。",
    sonicOff: "需要先开启声音分析。当前实例设置了 ROOMUSIC_SONIC_ANALYSIS=off。",
    generatedToday: "今天已生成",
    accounts: (count: number) => `${n(count)} 个账号`,
    schedule: "更新时间",
    scheduleValue: (timezone: string) => `每天 0 点（${timezone}）`,
    loading: "正在读取推荐设置…",
    changeFailed: "无法更改每日推荐",
  },
  en: {
    dailyMix: "Daily Mix",
    dailyMixDescription:
      "Every day at midnight, builds about 50 songs for each account from their listening history. It appears on Overview and in My Playlists, and third-party clients can see it too. Applies to all accounts.",
    sonicOff: "Turn on sound analysis first. This instance sets ROOMUSIC_SONIC_ANALYSIS=off.",
    generatedToday: "Generated today",
    accounts: (count: number) => (count === 1 ? "1 account" : `${n(count)} accounts`),
    schedule: "Updates",
    scheduleValue: (timezone: string) => `Daily at midnight (${timezone})`,
    loading: "Loading recommendation settings…",
    changeFailed: "Couldn't change Daily Mix",
  },
});
