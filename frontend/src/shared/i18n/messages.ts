import { currentLocale, type Locale, useLocale } from "./locale";

/** 一条词条：固定文字，或接收数量、名称等参数、返回文字（或带链接的 ReactNode）的函数。 */
type Entry = string | ((...args: never[]) => unknown);

/** 英文词条的类型由中文推出：键必须一一对应，字符串对字符串，函数的参数相同（返回字符串的函数不要求返回同样的字面量）。 */
export type Translation<T> = {
  readonly [K in keyof T]: T[K] extends string ? string : T[K] extends (...args: infer A) => infer R ? (...args: A) => R extends string ? string : R : T[K];
};

export type MessageCatalog<T> = Readonly<Record<Locale, T>>;

/**
 * 定义一组词条：中文是基准，英文缺键、多键或参数不同时 typecheck 失败。
 * 整句写成一条，带变量的句子写成函数，不要把一句话拆成几段分别翻译（英文语序不同）。
 */
export function defineMessages<T extends Readonly<Record<string, Entry>>>(messages: { zh: T; en: Translation<NoInfer<T>> }): MessageCatalog<T> {
  return { "zh-CN": messages.zh, en: messages.en as unknown as T };
}

/** 组件里按当前语言取词条；换语言时随之重新渲染。 */
export function useMessages<T>(catalog: MessageCatalog<T>): T {
  return catalog[useLocale().locale];
}

/** 非组件代码（报错文案、格式化、工具名）在调用时按当前语言取词条。 */
export function messagesFor<T>(catalog: MessageCatalog<T>): T {
  return catalog[currentLocale()];
}
