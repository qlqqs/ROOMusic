import { perLocale } from "../i18n";

const countFormatter = perLocale((locale) => new Intl.NumberFormat(locale));

/** 计数按当前语言加千位分隔符；数量来自接口，不虚构精度。 */
export function formatCount(value: number): string {
  return countFormatter().format(value);
}

const scanPercentFormatter = perLocale((locale) => new Intl.NumberFormat(locale, {
  style: "percent",
  minimumFractionDigits: 4,
  maximumFractionDigits: 4,
}));

/** 扫描进度传入 0 到 100 的百分数，固定显示四位小数。 */
export function formatScanPercent(percent: number): string {
  return scanPercentFormatter().format(percent / 100);
}

/** 从小到大的 token 档位；B 是最高档，不再进位。 */
const TOKEN_UNITS = [
  { size: 1_000, suffix: "K" },
  { size: 1_000_000, suffix: "M" },
  { size: 1_000_000_000, suffix: "B" },
] as const;

/**
 * token 数的写法（全项目统一）：不到 1,000 写原数，以上按 K、M、B 写，保留一位小数、去掉末尾的 .0（1,500 写“1.5K”，10,000,000 写“10M”）。
 * 取四舍五入后不到 1,000 的最小一档，所以 999,960 写“1M”，不写“1000K”。
 */
export function formatTokens(tokens: number): string {
  if (tokens < 1_000) return String(tokens);
  let text = String(tokens);
  for (const unit of TOKEN_UNITS) {
    const rounded = Math.round((tokens / unit.size) * 10) / 10;
    text = `${rounded}${unit.suffix}`;
    if (rounded < 1_000) break;
  }
  return text;
}
