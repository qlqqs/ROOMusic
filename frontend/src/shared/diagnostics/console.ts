// 控制台：本页最近 300 条留在内存（现场检查的 console 项），error 与 warn 上传。

import { record } from "./recorder";
import { clip, safeJson } from "./redact";

const CONSOLE_LIMIT = 300;
const CONSOLE_TEXT = 4 * 1024;

export type ConsoleEntry = { at: string; level: string; text: string };

const consoleRing: ConsoleEntry[] = [];

export function consoleEntries(): readonly ConsoleEntry[] {
  return consoleRing;
}

export function instrumentConsole(): () => void {
  const levels = ["error", "warn", "info", "log", "debug"] as const;
  const originals = levels.map((level) => [level, console[level]] as const);
  for (const [level, original] of originals) {
    console[level] = (...args: unknown[]) => {
      const text = clip(args.map((arg) => (typeof arg === "string" ? arg : safeJson(arg, CONSOLE_TEXT))).join(" "), CONSOLE_TEXT);
      consoleRing.push({ at: new Date().toISOString(), level, text });
      if (consoleRing.length > CONSOLE_LIMIT) consoleRing.splice(0, consoleRing.length - CONSOLE_LIMIT);
      if (level === "error" || level === "warn") record("console", { level, text });
      original.apply(console, args);
    };
  }
  return () => {
    for (const [level, original] of originals) console[level] = original;
  };
}
