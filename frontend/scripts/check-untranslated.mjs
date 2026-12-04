// 列出界面源码里还没迁入词条的中文字面量，以及写死 "zh-CN" 的格式化（多语言迁移的进度检查）。
// 用法：node scripts/check-untranslated.mjs [目录…] [--list]
//   不带目录时扫描整个 src；--list 逐行列出，否则按目录汇总。还有剩余时退出码为 1。
// 不算：测试（*.test.*、src/test/）、词条文件（messages.ts）、解码器（decoders.ts，报错只用于开发诊断）、注释，以及只给开发者看的报错与日志（throw new …Error、console.*）。
// 其余例外写在 untranslated-allowlist.txt：一行一个路径（整个文件），或“路径: 片段”（该文件里含这个片段的行）。
import console from "node:console";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const args = process.argv.slice(2);
const list = args.includes("--list");
const targets = args.filter((arg) => !arg.startsWith("--"));
const CJK = /[\u3001-\u303f\u3400-\u9fff\uf900-\ufaff\uff01-\uff60]/;
/** 写死语言的格式化：应改用 shared/i18n 的 perLocale 或 shared/lib 的格式化函数。 */
const FIXED_LOCALE = /["']zh-CN["']/;
const DEV_ONLY = /throw new [\w.]*Error\(|new [\w.]*DecodeError\(|console\.(log|info|warn|error|debug)\(/;

const allow = { files: new Set(), fragments: new Map() };
for (const raw of readFileSync(join(root, "scripts/untranslated-allowlist.txt"), "utf8").split("\n")) {
  const line = raw.trim();
  if (line === "" || line.startsWith("#")) continue;
  const at = line.indexOf(": ");
  if (at === -1) allow.files.add(line);
  else allow.fragments.set(line.slice(0, at), [...(allow.fragments.get(line.slice(0, at)) ?? []), line.slice(at + 2)]);
}

function* walk(path) {
  if (statSync(path).isDirectory()) {
    for (const name of readdirSync(path)) yield* walk(join(path, name));
  } else if (/\.tsx?$/.test(path)) {
    yield path;
  }
}

/** 去掉注释，保留换行以便报行号；字符串、模板（含嵌套的 ${…}）与正则里的 // 不当注释。 */
function stripComments(source) {
  let out = "";
  // 栈：模板字符串里每进入一层 ${…} 记下当时的花括号深度，遇到配对的 } 回到模板。
  const templates = [];
  let depth = 0;
  let quote = null;
  for (let i = 0; i < source.length; i += 1) {
    const char = source[i];
    if (quote !== null) {
      out += char;
      if (char === "\\") out += source[++i] ?? "";
      else if (quote === "`" && char === "$" && source[i + 1] === "{") {
        out += "{";
        i += 1;
        templates.push(depth);
        depth += 1;
        quote = null;
      } else if (char === quote) quote = null;
      continue;
    }
    if (char === "/" && source[i + 1] === "*") {
      const end = source.indexOf("*/", i + 2);
      const stop = end === -1 ? source.length : end + 2;
      out += source.slice(i, stop).replace(/[^\n]/g, "");
      i = stop - 1;
      continue;
    }
    if (char === "/" && source[i + 1] === "/") {
      while (i < source.length && source[i] !== "\n") i += 1;
      out += "\n";
      continue;
    }
    // 正则字面量（前一个非空白字符是运算符或括号）原样跳过，里面的引号不当字符串。
    if (char === "/" && source[i + 1] !== ">" && /(^|[=(,:[!&|?{};])\s*$/.test(out)) {
      let k = i + 1;
      let inClass = false;
      while (k < source.length && source[k] !== "\n") {
        if (source[k] === "\\") k += 1;
        else if (source[k] === "[") inClass = true;
        else if (source[k] === "]") inClass = false;
        else if (source[k] === "/" && !inClass) break;
        k += 1;
      }
      out += source.slice(i, k + 1);
      i = k;
      continue;
    }
    if (char === "{") depth += 1;
    else if (char === "}") {
      depth -= 1;
      if (templates.length > 0 && templates[templates.length - 1] === depth) {
        templates.pop();
        out += char;
        quote = "`";
        continue;
      }
    }
    if (char === '"' || char === "'" || char === "`") quote = char;
    out += char;
  }
  return out;
}

const counts = new Map();
let total = 0;
for (const target of targets.length > 0 ? targets : ["src"]) {
  for (const file of walk(join(root, target))) {
    const path = relative(root, file);
    if (/\.test\.tsx?$/.test(path) || path.startsWith("src/test/") || /\/messages\.tsx?$/.test(path) || path.endsWith("/decoders.ts") || path.startsWith("src/shared/i18n/") || allow.files.has(path)) continue;
    const fragments = allow.fragments.get(path) ?? [];
    // 写在 messages.ts 以外的 defineMessages(...)：zh 一段是词条本身，不算。
    let inZh = false;
    stripComments(readFileSync(file, "utf8"))
      .split("\n")
      .forEach((line, index) => {
        if (/^\s*zh: \{/.test(line)) inZh = true;
        else if (inZh && /^\s*en: \{/.test(line)) inZh = false;
        if (inZh) return;
        if (!(CJK.test(line) || FIXED_LOCALE.test(line)) || DEV_ONLY.test(line) || fragments.some((fragment) => line.includes(fragment))) return;
        total += 1;
        const dir = dirname(path);
        counts.set(dir, (counts.get(dir) ?? 0) + 1);
        if (list) console.log(`${path}:${index + 1}: ${line.trim()}`);
      });
  }
}
if (!list) for (const [dir, count] of [...counts].sort((a, b) => b[1] - a[1])) console.log(`${String(count).padStart(5)}  ${dir}`);
console.log(`剩余 ${total} 行`);
process.exitCode = total === 0 ? 0 : 1;
