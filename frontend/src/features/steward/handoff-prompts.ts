import { messagesFor } from "../../shared/i18n";
import { stewardMessages } from "./messages";
// 管理列表“交给管家”填进输入框的提示，也是管家空白对话在这些页面给的建议：两处同源，写法一致。
// 提示只说哪个页面的哪个列表，具体的项由管家自己用工具查；带筛选时由列表页在后面加“（类别：…）”。

export const handoffPrompts = {
  get inbox() { return messagesFor(stewardMessages).hoInbox; },
  get sources() { return messagesFor(stewardMessages).hoSources; },
  get artistCandidates() { return messagesFor(stewardMessages).hoArtists; },
  /** “关于”页反馈组：请管家调查用户遇到的问题并写问题报告，后面留给用户写情况。 */
  get reportIssue() { return messagesFor(stewardMessages).hoReportIssue; },
};
