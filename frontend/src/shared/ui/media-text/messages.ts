import { defineMessages } from "../../i18n";

/** 简介、图片与介绍的来源名，以及“模型补全”的按钮与进展。 */
export const mediaTextMessages = defineMessages({
  zh: {
    wikipedia: "维基百科",
    manual: "管理员提供",
    webSearch: "网络搜索",
    plugin: (id: string) => `插件 ${id}`,
    modelFill: "模型补全：联网写一段带引用的介绍",
    modelQueued: "已排队",
    modelQueuedAt: (position: number, total: number) => `排队 ${position}/${total}`,
    modelWriting: "模型正在写",
    modelShelved: "模型没找到可靠资料",
  },
  en: {
    wikipedia: "Wikipedia",
    manual: "Provided by an admin",
    webSearch: "Web search",
    plugin: (id) => `Plugin ${id}`,
    modelFill: "Model fill-in: write a cited description from the web",
    modelQueued: "Queued",
    modelQueuedAt: (position, total) => `Queued ${position}/${total}`,
    modelWriting: "Model is writing",
    modelShelved: "Model found no reliable source",
  },
});
