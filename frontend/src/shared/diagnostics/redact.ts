// 诊断记录的屏蔽：凭据只留“有没有值”。后端入库前和收到现场检查结果后按同一条键名规则再过一遍（clientevents/redact.go）；
// 管家对话与记忆接口的请求体、响应体由后端按路径去掉、现场检查也由后端拒绝（路径清单只在后端定义一处）。
// 前端只管后端看不到的两处私人内容：页面上标了 PRIVATE_PROPS 的元素，以及查询缓存里的对话与记忆（各功能导出，app/query-cache-snapshot.ts 使用）。

export const REDACTED = "[redacted]";
/** 私人内容在页面文字与截图里的替代。 */
export const PRIVATE_TEXT = "[private]";
/** 页面上的私人区域（管家对话、会话标题、记忆正文）：组件展开 PRIVATE_PROPS 标注，采集与截图按 PRIVATE_SELECTOR 识别。 */
export const PRIVATE_PROPS = { "data-diagnostics-private": "" } as const;
export const PRIVATE_SELECTOR = "[data-diagnostics-private]";

/** 键名像凭据的值一律屏蔽（请求体、JSON 响应体、本地存储、查询参数）。与后端 clientevents/redact.go 的 clientCredentialKey 一致。 */
// 不按 `_key$` 匹配：sort_key、group_key 等普通字段很多，屏蔽它们会让响应体失去排查价值。
const SECRET_KEY = /password|passwd|secret|token|cookie|credential|cipher|api[_-]?key|private[_-]?key|custom[_-]?key|^key$|^pin$|^sig$|signature|^auth$|authorization|^code$/i;

const encoder = new TextEncoder();
const decoder = new TextDecoder();

/** UTF-8 字节数：后端的大小上限都按字节计，中文一个字是 3 字节。 */
export function utf8Bytes(text: string): number {
  return encoder.encode(text).length;
}

export function isSecretKey(key: string): boolean {
  return SECRET_KEY.test(key);
}


/**
 * 网址：去掉用户名与密码，凭据样式的查询参数值换成 [redacted]。
 * 同源网址只保留路径与查询串，外站保留完整地址。解析不了的原样截短。
 */
export function redactUrl(raw: string): string {
  let url: URL;
  try {
    url = new URL(raw, location.href);
  } catch {
    return raw.slice(0, 2048);
  }
  url.username = "";
  url.password = "";
  for (const key of [...url.searchParams.keys()]) {
    if (isSecretKey(key)) url.searchParams.set(key, REDACTED);
  }
  const text = url.origin === location.origin ? `${url.pathname}${url.search}` : url.toString();
  return text.slice(0, 2048);
}

/** 网址里的路径部分（不含查询串）：作为事件的 route 与聚合的键。 */
export function pathOf(raw: string): string {
  try {
    const url = new URL(raw, location.href);
    return url.origin === location.origin ? url.pathname : `${url.origin}${url.pathname}`;
  } catch {
    return raw.split("?")[0] ?? raw;
  }
}

/** 递归屏蔽 JSON 值里凭据样式的键。 */
export function redactJson(value: unknown, depth = 0): unknown {
  if (depth > 40) return "[too deep]";
  if (Array.isArray(value)) return value.map((item) => redactJson(item, depth + 1));
  if (typeof value === "object" && value !== null) {
    const result: Record<string, unknown> = {};
    for (const [key, item] of Object.entries(value)) {
      if (isSecretKey(key)) result[key] = item === null || item === "" ? item : REDACTED;
      else result[key] = redactJson(item, depth + 1);
    }
    return result;
  }
  return value;
}

/** 按 UTF-8 字节截短，不切断多字节字符。 */
function clipBytes(text: string, limitBytes: number): { text: string; truncated: boolean } {
  const bytes = encoder.encode(text);
  if (bytes.length <= limitBytes) return { text, truncated: false };
  let cut = limitBytes;
  // 落在续字节（10xxxxxx）上时退到这个字符的开头。
  while (cut > 0 && ((bytes[cut] ?? 0) & 0xc0) === 0x80) cut -= 1;
  return { text: decoder.decode(bytes.subarray(0, cut)), truncated: true };
}

/** 文本形式的请求体或响应体：是 JSON 就按键名屏蔽后重新序列化，否则原样截短。上限按 UTF-8 字节计。 */
export function redactBodyText(text: string, limitBytes: number): { text: string; truncated: boolean } {
  let output = text;
  try {
    output = JSON.stringify(redactJson(JSON.parse(text)));
  } catch {
    // 不是 JSON（HTML 回落页、纯文本报错）：原样保留，正是排查需要的内容。
  }
  return clipBytes(output, limitBytes);
}

/** 任意值转成有上限的 JSON 文本（控制台参数、缓存数据）；循环引用与不能序列化的值写成说明。 */
export function safeJson(value: unknown, limit: number): string {
  const seen = new WeakSet<object>();
  let text: string;
  try {
    text =
      JSON.stringify(value, (_key, item: unknown) => {
        if (typeof item === "bigint") return item.toString();
        if (typeof item === "function") return `[function ${item.name}]`;
        if (item instanceof Error) return { name: item.name, message: item.message, stack: item.stack };
        if (item instanceof Map) return Object.fromEntries([...item.entries()].map(([key, value]) => [String(key), value as unknown]));
        if (item instanceof Set) return [...item];
        if (typeof item === "object" && item !== null) {
          if (seen.has(item)) return "[circular]";
          seen.add(item);
          if (typeof Element !== "undefined" && item instanceof Element) return `<${item.tagName.toLowerCase()}>`;
        }
        return item;
      }) ?? String(value);
  } catch (error) {
    text = `[unserializable: ${error instanceof Error ? error.message : String(error)}]`;
  }
  return text.length > limit ? `${text.slice(0, limit)}…[truncated]` : text;
}

/** 按 UTF-16 长度截短字符串，不切断代理对。 */
export function clip(text: string, limit: number): string {
  if (text.length <= limit) return text;
  const cut = Array.from(text.slice(0, limit + 1)).slice(0, -1).join("");
  return `${cut}…`;
}
