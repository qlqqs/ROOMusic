import * as d from "./decode";

// 艺人简介、艺人图片与专辑介绍共用的来源与引用。
// 固定来源由各自的解码器列出；插件写入的来源是 plugin:<id>。网络搜索（web_search）是模型联网写的，
// citations 是它依据的网页（标题是外部的不可信文本），其余来源为空数组。

export type PluginSource = `plugin:${string}`;
const PLUGIN_SOURCE = /^plugin:[a-z0-9-]{3,40}$/;

/** 固定来源之一，或插件来源 plugin:<id>。 */
export function mediaSourceOf<const V extends readonly string[]>(values: V): d.Decoder<V[number] | PluginSource> {
  const fixed = d.oneOf(values);
  return (input, path) => {
    if (typeof input === "string" && PLUGIN_SOURCE.test(input)) return input as PluginSource;
    return fixed(input, path);
  };
}

/** 外部给的文字（作者、许可、地址）：可以没有，有就不能为空。只按纯文本显示。 */
export const externalText = (max: number) => d.nullable(d.string({ min: 1, max }));

const citationDecoder = d.object({ url: d.string({ min: 1, max: 2048 }), title: d.string({ max: 500 }) });
export const citationsDecoder = d.array(citationDecoder, { max: 5 });
export type MediaCitationDTO = d.Infer<typeof citationDecoder>;

// 简介与介绍最多 4000 个字符，按码点计（与后端按 rune 计一致），扩展区汉字算一个字。
export const MAX_MEDIA_TEXT_CHARS = 4000;
const boundedText = d.string({ min: 1, max: MAX_MEDIA_TEXT_CHARS * 2 });
export const mediaTextDecoder: d.Decoder<string> = (input, path) => {
  const text = boundedText(input, path);
  if (Array.from(text).length > MAX_MEDIA_TEXT_CHARS) throw new d.DecodeError(path, `超过 ${MAX_MEDIA_TEXT_CHARS} 个字符`);
  return text;
};

/** 简介与介绍的语言：中文、英文各存一份，显示时先取界面语言的那份。 */
export const MEDIA_LANGS = ["zh", "en"] as const;
export type MediaLang = (typeof MEDIA_LANGS)[number];
export const mediaLangDecoder = d.oneOf(MEDIA_LANGS);
