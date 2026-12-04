import { defineMessages, messagesFor } from "./messages";

/** 拼接界面文字用的标点：中文用全角，英文用半角加空格。作品名中文用书名号，英文用引号。 */
export const punctuation = defineMessages({
  zh: {
    list: "、",
    clause: "，",
    item: "；",
    colon: "：",
    paren: (text: string) => `（${text}）`,
    work: (title: string) => `《${title}》`,
    labelValue: (label: string, value: string) => `${label}：${value}`,
  },
  en: {
    list: ", ",
    clause: ", ",
    item: "; ",
    colon: ": ",
    paren: (text) => ` (${text})`,
    work: (title) => `“${title}”`,
    labelValue: (label, value) => `${label}: ${value}`,
  },
});

/** 当前语言的标点（调用时取）。 */
export function punct() {
  return messagesFor(punctuation);
}
