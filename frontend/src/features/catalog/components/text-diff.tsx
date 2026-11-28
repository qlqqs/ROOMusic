import type { ReactNode } from "react";
import styles from "./text-diff.module.css";

type Part = { text: string; changed: boolean };

// 逐字比较的上限：超过时整段当作不同，不做平方级的比较。
const MAX_DIFF_CHARS = 400;

/** 两段文字逐字比较（最长公共子序列）：各自哪些字是对方没有的。 */
export function diffParts(a: string, b: string): [Part[], Part[]] {
  const x = Array.from(a);
  const y = Array.from(b);
  if (x.length > MAX_DIFF_CHARS || y.length > MAX_DIFF_CHARS) return [[{ text: a, changed: true }], [{ text: b, changed: true }]];
  const width = y.length + 1;
  const lengths = new Uint16Array((x.length + 1) * width);
  for (let i = x.length - 1; i >= 0; i--) {
    for (let j = y.length - 1; j >= 0; j--) {
      lengths[i * width + j] = x[i] === y[j] ? (lengths[(i + 1) * width + j + 1] ?? 0) + 1 : Math.max(lengths[(i + 1) * width + j] ?? 0, lengths[i * width + j + 1] ?? 0);
    }
  }
  const left: Part[] = [];
  const right: Part[] = [];
  const push = (parts: Part[], char: string, changed: boolean) => {
    const last = parts.at(-1);
    if (last !== undefined && last.changed === changed) last.text += char;
    else parts.push({ text: char, changed });
  };
  let i = 0;
  let j = 0;
  while (i < x.length && j < y.length) {
    if (x[i] === y[j]) {
      push(left, x[i] ?? "", false);
      push(right, y[j] ?? "", false);
      i += 1;
      j += 1;
    } else if ((lengths[(i + 1) * width + j] ?? 0) >= (lengths[i * width + j + 1] ?? 0)) {
      push(left, x[i] ?? "", true);
      i += 1;
    } else {
      push(right, y[j] ?? "", true);
      j += 1;
    }
  }
  for (; i < x.length; i++) push(left, x[i] ?? "", true);
  for (; j < y.length; j++) push(right, y[j] ?? "", true);
  return [left, right];
}

/** 一边的文字，和对方不同的字加下划线；mark 决定下划线是金色（采用后会显示的一边）还是灰色。不同的字只靠下划线区分，读屏读整段文字。 */
export function DiffText({ parts, mark }: { parts: readonly Part[]; mark: "accent" | "muted" }): ReactNode {
  return (
    <span className={styles.text}>
      {parts.map((part, index) =>
        part.changed ? (
          <span key={index} className={mark === "accent" ? styles.accent : styles.muted}>
            {part.text}
          </span>
        ) : (
          part.text
        ),
      )}
    </span>
  );
}
