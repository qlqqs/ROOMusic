import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { AppRoot } from "./app/providers";
import { createAppRuntime } from "./app/runtime";
import { installDiagnostics, recordRenderError } from "./shared/diagnostics";
import { initColorScheme } from "./shared/lib/color-scheme";
import "./styles/tokens.css";
import "./styles/base.css";
import "./styles/select.css";

const container = document.getElementById("root");
if (container === null) throw new Error("缺少 #root 容器");

initColorScheme();
// 页面诊断先于应用装上：登录前的请求与错误也要记下（登录后补传）。
installDiagnostics();
const runtime = createAppRuntime();
runtime.start();
// 渲染错误被错误边界接住后不会冒到 window，由这里交给页面诊断（带组件栈）；控制台照常输出。
const onRenderError = (caught: boolean) => (error: unknown, info: { componentStack?: string | undefined }) => {
  console.error(error);
  recordRenderError(error, info.componentStack, caught);
};
createRoot(container, { onCaughtError: onRenderError(true), onUncaughtError: onRenderError(false) }).render(
  <StrictMode>
    <AppRoot runtime={runtime} />
  </StrictMode>,
);
