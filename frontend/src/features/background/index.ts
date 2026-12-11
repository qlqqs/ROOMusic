// background 的公开入口：后台处理页的队列表。各项开关仍由各自的功能模块提供，页面在 app 层组合。
export { BackgroundQueuesSection } from "./components/background-queues-section";
export { backgroundKeys } from "./query-keys";
export { decodeBackgroundQueues, type BackgroundQueuesDTO } from "./api/decoders";
