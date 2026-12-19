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

/** 文字里有汉字就当作中文，否则当作英文。 */
export function mediaTextLangOf(text: string): "zh" | "en" {
  return /\p{Script=Han}/u.test(text) ? "zh" : "en";
}

/**
 * 模型补全单项的状态（GET/POST /artists/{id}/description-model、/releases/{id}/description-model）：
 * configured 为整理模型与网页搜索都配好；can_start 为这一项现在可以排进模型补全；queue 为本轮里的位置（从 1 起），不在本轮时为 null。
 * usage 是这一项本轮已用的工具调用与 token，以及单项上限。
 */
export const DESCRIPTION_MODEL_STATES = ["none", "queued", "running", "shelved"] as const;
const usageCount = () => d.integer({ min: 0 });
export const descriptionModelDecoder = d.object({
  configured: d.boolean(),
  can_start: d.boolean(),
  can_stop: d.boolean(),
  state: d.oneOf(DESCRIPTION_MODEL_STATES),
  queue: d.nullable(d.object({ generation: usageCount(), position: d.integer({ min: 1 }), total: d.integer({ min: 1 }) })),
  usage: d.object({ tool_calls: usageCount(), tokens: usageCount(), tool_call_limit: d.integer({ min: 1 }), token_limit: d.integer({ min: 1 }) }),
});
export const decodeDescriptionModel = d.defineDecoder(descriptionModelDecoder);
export type DescriptionModelDTO = d.Infer<typeof descriptionModelDecoder>;
