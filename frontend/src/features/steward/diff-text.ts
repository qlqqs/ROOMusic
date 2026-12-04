import { messagesFor } from "../../shared/i18n";
import { stewardMessages } from "./messages";
// 修改方案里旧值与新值的字符差异：按 Unicode 码点做最长公共子序列，标出两边改动的片段。

export interface DiffSegment {
  text: string;
  changed: boolean;
}

export interface DiffResult {
  before: DiffSegment[];
  after: DiffSegment[];
}

/** 修改方案里表示“没有值”的占位。 */
export const emptyValue = (): string => messagesFor(stewardMessages).emptyParen;

const MAX_LENGTH = 200;
const MIN_COMMON_RATIO = 0.4;

/**
 * 返回两边的片段；任一边是空值占位、任一边过长、或相同部分太少（整体替换）时返回 null，
 * 调用方只画整块底色、不标片段。
 */
export function diffText(before: string, after: string): DiffResult | null {
  if (before === emptyValue() || after === emptyValue()) return null;
  const a = Array.from(before);
  const b = Array.from(after);
  if (a.length === 0 || b.length === 0) return null;
  if (a.length > MAX_LENGTH || b.length > MAX_LENGTH) return null;

  const n = a.length;
  const m = b.length;
  // table[i * (m + 1) + j]：a[i..] 与 b[j..] 的最长公共子序列长度。
  const table = new Uint16Array((n + 1) * (m + 1));
  const lcs = (i: number, j: number) => table[i * (m + 1) + j] ?? 0;
  const charA = (i: number) => a[i] ?? "";
  const charB = (j: number) => b[j] ?? "";
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      table[i * (m + 1) + j] = charA(i) === charB(j) ? lcs(i + 1, j + 1) + 1 : Math.max(lcs(i + 1, j), lcs(i, j + 1));
    }
  }
  if (lcs(0, 0) < Math.max(n, m) * MIN_COMMON_RATIO) return null;

  const left: DiffSegment[] = [];
  const right: DiffSegment[] = [];
  let i = 0;
  let j = 0;
  while (i < n || j < m) {
    if (i < n && j < m && charA(i) === charB(j)) {
      push(left, charA(i), false);
      push(right, charB(j), false);
      i++;
      j++;
    } else if (j < m && (i >= n || lcs(i, j + 1) >= lcs(i + 1, j))) {
      push(right, charB(j), true);
      j++;
    } else {
      push(left, charA(i), true);
      i++;
    }
  }
  return { before: left, after: right };
}

function push(segments: DiffSegment[], char: string, changed: boolean) {
  const last = segments[segments.length - 1];
  if (last && last.changed === changed) last.text += char;
  else segments.push({ text: char, changed });
}
