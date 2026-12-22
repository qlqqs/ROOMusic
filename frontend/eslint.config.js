import eslint from "@eslint/js";
import typescriptPlugin from "@typescript-eslint/eslint-plugin";
import reactHooks from "eslint-plugin-react-hooks";
import { moduleBoundaries } from "./eslint/module-boundaries.js";

export default [
  { ignores: ["dist/**", "node_modules/**", "playwright-report/**", "test-results/**", "coverage/**"] },
  eslint.configs.recommended,
  ...typescriptPlugin.configs["flat/recommended"],
  reactHooks.configs.flat.recommended,
  {
    rules: {
      "@typescript-eslint/no-unused-vars": ["error", { argsIgnorePattern: "^_", varsIgnorePattern: "^_" }],
      "@typescript-eslint/no-non-null-assertion": "error",
      // 请求只经 shared/api 发出：组件与 hook 不直接调用 fetch。
      "no-restricted-globals": ["error", { name: "fetch", message: "请经 shared/api 的 apiRequest 发送请求。" }],
      "no-restricted-properties": [
        "error",
        { object: "window", property: "fetch", message: "请经 shared/api 的 apiRequest 发送请求。" },
        { object: "globalThis", property: "fetch", message: "请经 shared/api 的 apiRequest 发送请求。" },
      ],
    },
  },
  {
    // 请求层本身，以及页面诊断（包装全局 fetch 记录所有请求；现场检查经浏览器重发本站 GET）。
    files: ["src/shared/api/request.ts", "src/shared/diagnostics/network.ts", "src/shared/diagnostics/probe.ts"],
    rules: { "no-restricted-globals": "off", "no-restricted-properties": "off" },
  },
  {
    // 测试与测试数据可以直接引用内部模块。
    files: ["src/**/*.{ts,tsx}"],
    ignores: ["**/*.test.{ts,tsx}", "src/test/**"],
    plugins: { roomusic: { rules: { "module-boundaries": moduleBoundaries } } },
    rules: { "roomusic/module-boundaries": "error" },
  },
];
