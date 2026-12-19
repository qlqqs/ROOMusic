import { defineMessages } from "../../i18n";

/** 简介、图片与介绍的来源名。 */
export const mediaTextMessages = defineMessages({
  zh: {
    wikipedia: "维基百科",
    manual: "管理员提供",
    webSearch: "网络搜索",
    plugin: (id: string) => `插件 ${id}`,
  },
  en: {
    wikipedia: "Wikipedia",
    manual: "Provided by an admin",
    webSearch: "Web search",
    plugin: (id) => `Plugin ${id}`,
  },
});
