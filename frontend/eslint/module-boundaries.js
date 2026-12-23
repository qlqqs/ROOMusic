import { dirname, relative, resolve, sep } from "node:path";

const sourceRoot = resolve(import.meta.dirname, "../src");

/**
 * 除 index 与 api/decoders 外，另行开放的模块。index 会连带组件与样式，所以：
 * catalog 的两份摘要供别的解码器复用，steward 的 chat 供外壳按需加载。
 */
const extraEntries = new Set(["catalog/api/artist-summary", "catalog/api/track-summary", "steward/chat"]);

function locate(path) {
  const [layer, feature, ...rest] = relative(sourceRoot, path).split(sep);
  return { layer, feature, entry: rest.join("/") || "index" };
}

function isPublic({ feature, entry }) {
  return entry === "index" || entry === "api/decoders" || extraEntries.has(`${feature}/${entry}`);
}

/** 模块边界：shared 不引用 app 和功能，功能不引用 app，引用别的功能只经它的公开入口。 */
export const moduleBoundaries = {
  meta: {
    type: "problem",
    schema: [],
    messages: {
      shared: "shared 不能引用 app 或功能。",
      app: "功能不能引用 app。",
      entry: "请经 features/{{feature}} 的公开入口引用（index 或 api/decoders）；需要的内容没有导出时，加到它的 index。",
    },
  },
  create(context) {
    const from = locate(context.filename);
    const check = (node) => {
      const specifier = node.source?.value;
      if (typeof specifier !== "string" || !specifier.startsWith(".")) return;
      const to = locate(resolve(dirname(context.filename), specifier));
      if (from.layer === "shared" && (to.layer === "app" || to.layer === "features")) context.report({ node, messageId: "shared" });
      else if (from.layer === "features" && to.layer === "app") context.report({ node, messageId: "app" });
      else if (to.layer === "features" && !(from.layer === "features" && from.feature === to.feature) && !isPublic(to)) {
        context.report({ node, messageId: "entry", data: { feature: to.feature } });
      }
    };
    return { ImportDeclaration: check, ExportNamedDeclaration: check, ExportAllDeclaration: check, ImportExpression: check };
  },
};
