import { defineMessages } from "../i18n";

/** 请求失败的通用文案：按错误码选，不比较后端 message 的字符串。 */
export const apiMessages = defineMessages({
  zh: {
    unauthorized: "登录已失效，请重新登录。",
    forbidden: "你没有权限执行此操作。",
    notFound: "请求的内容不存在或已被移除。",
    methodNotAllowed: "服务器不支持此操作。",
    databaseUnavailable: "服务暂时不可用，请稍后重试。",
    wrongOrigin: "请使用正确的网址打开页面后重试。",
    aborted: "请求已取消。",
    offline: "当前处于离线状态，未提交。",
    writeOutcomeUnknown: "连接已断开，无法确认操作是否完成。请先刷新页面查看结果，再决定是否重试。",
    unreachable: "无法连接到服务器，请检查网络后重试。",
    invalidResponse: "服务器返回的内容无法识别，请稍后重试。",
    serverError: "服务器出错，请稍后重试。",
    requestFailed: "请求未能完成。",
    unknownError: "发生未知错误，请刷新页面后重试。",
  },
  en: {
    unauthorized: "Your session has expired. Sign in again.",
    forbidden: "You don't have permission to do this.",
    notFound: "The requested item doesn't exist or has been removed.",
    methodNotAllowed: "The server doesn't support this action.",
    databaseUnavailable: "The service is temporarily unavailable. Try again later.",
    wrongOrigin: "Open this page from the correct address and try again.",
    aborted: "The request was canceled.",
    offline: "You're offline. Nothing was submitted.",
    writeOutcomeUnknown: "The connection was lost, so it's unclear whether the action finished. Refresh the page to check the result before you try again.",
    unreachable: "Can't connect to the server. Check your network and try again.",
    invalidResponse: "The server sent a response that couldn't be read. Try again later.",
    serverError: "Server error. Try again later.",
    requestFailed: "The request couldn't be completed.",
    unknownError: "An unknown error occurred. Refresh the page and try again.",
  },
});
