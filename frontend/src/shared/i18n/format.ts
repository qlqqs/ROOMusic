import { currentLocale, type Locale } from "./locale";

/**
 * 按语言各建一次、之后复用的对象（Intl 格式化器、排序器）：调用时按当前语言取。
 * 例：const countFormat = perLocale((locale) => new Intl.NumberFormat(locale)); countFormat().format(n)
 */
export function perLocale<T>(make: (locale: Locale) => T): () => T {
  const made = new Map<Locale, T>();
  return () => {
    const locale = currentLocale();
    let value = made.get(locale);
    if (value === undefined) {
      value = make(locale);
      made.set(locale, value);
    }
    return value;
  };
}

/** 界面文字的排序：按当前语言，数字按大小（“2”排在“10”前），不分大小写与重音。 */
export const textCollator = perLocale((locale) => new Intl.Collator(locale, { numeric: true, sensitivity: "base" }));

/** 地区代码（如 GB）的显示名，按当前语言。 */
export const regionNames = perLocale((locale) => new Intl.DisplayNames([locale], { type: "region" }));
