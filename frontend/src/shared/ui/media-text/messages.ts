import type { MediaLang } from "../../api/media-text";
import { defineMessages } from "../../i18n";

/** 简介、图片与介绍的来源名，以及编辑框的语言切换。语言名在两种界面里都用各自的写法（中文、English）。 */
export const mediaTextMessages = defineMessages({
  zh: {
    wikipedia: "维基百科",
    manual: "管理员提供",
    webSearch: "网络搜索",
    plugin: (id: string) => `插件 ${id}`,
    language: "语言",
    languageZh: "中文",
    languageEn: "English",
    unsaved: "（有未保存的修改）",
    loading: "正在读取…",
    loadFailed: (lang: MediaLang) => `无法读取${lang === "zh" ? "中文" : "英文"}内容，请重试。`,
    discardTitle: "放弃未保存的修改？",
    discardBody: "你的修改还没有保存，关闭编辑框后会丢失。",
    discard: "放弃修改",
  },
  en: {
    wikipedia: "Wikipedia",
    manual: "Provided by an admin",
    webSearch: "Web search",
    plugin: (id) => `Plugin ${id}`,
    language: "Language",
    languageZh: "中文",
    languageEn: "English",
    unsaved: " (unsaved changes)",
    loading: "Loading…",
    loadFailed: (lang) => `Couldn't load the ${lang === "zh" ? "Chinese" : "English"} text. Try again.`,
    discardTitle: "Discard unsaved changes?",
    discardBody: "Your changes haven't been saved and will be lost when you close the editor.",
    discard: "Discard changes",
  },
});
